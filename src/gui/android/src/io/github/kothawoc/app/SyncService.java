package io.github.kothawoc.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.app.Activity;
import android.app.ActivityManager;
import android.media.projection.MediaProjection;
import android.media.projection.MediaProjectionManager;
import android.content.Context;
import android.content.Intent;
import android.media.AudioManager;
import android.content.IntentFilter;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.Process;
import android.provider.MediaStore;
import android.provider.Settings;
import android.system.ErrnoException;
import android.system.Os;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.IOException;
import java.io.OutputStream;
import java.net.URLConnection;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.HashMap;
import java.util.Map;

/** Keeps the core running while the window is closed. */
public class SyncService extends Service {
    private static final String STOP = "io.github.kothawoc.app.STOP", LOOK = "io.github.kothawoc.app.LOOK";
    static final String SOUND = "io.github.kothawoc.app.SOUND", SCREEN = "io.github.kothawoc.app.SCREEN", LEAVE = "leave", DEVICE = "device";

    private static volatile SyncService shown;
    private static volatile boolean soundGiven, screenGiven, filming;

    // In gui/core/jni_android.c.
    private static native String startCore(String options);
    private static native void setLanguage(String code);
    private static native void stopCore();
    private static native void setNetworks(String json);

    private static boolean started;
    private static volatile Context context;
    private static int notes = 10; // the last id used
    private static final Map<Network, LinkProperties> networks = new HashMap<>();

    /** Null until it starts. */
    static Context context() {
        return context;
    }

    // There once the user has stopped it, until the app is opened. Android starts some services
    // by itself again, such as the one for notifications. A file, as the window is another process.
    private static File offFile(Context c) {
        return new File(c.getNoBackupFilesDir(), "off");
    }

    static boolean off(Context c) {
        return offFile(c).exists();
    }

    /** As the button of the notification does. */
    static void stop(Context c) {
        c.startService(new Intent(c, SyncService.class).setAction(STOP));
    }

    /** From the window, which is in another process. */
    static void begin(Context c) {
        offFile(c).delete();
        c.startForegroundService(new Intent(c, SyncService.class));
    }

    /** The user may have allowed something in the window. */
    static void look(Context c) {
        try {
            c.startService(new Intent(c, SyncService.class).setAction(LOOK));
        } catch (IllegalStateException e) { // the window is gone again
            Log.i("kothawoc", "not told", e);
        }
    }

    static void start(Context c) {
        offFile(c).delete();
        c.startForegroundService(new Intent(c, SyncService.class));
        startOnce(c.getApplicationContext());
    }

    /** The core belongs to the process, not to one service or window. */
    private static synchronized void startOnce(Context c) {
        if (started)
            return;
        started = true;
        File data = new File(c.getFilesDir(), "profile");
        data.mkdirs();
        String options;
        try {
            // Libraries expect these. Android does not set them.
            Os.setenv("HOME", c.getNoBackupFilesDir().getPath(), true);
            Os.setenv("TMPDIR", c.getCacheDir().getPath(), true);
            String name = Settings.Global.getString(c.getContentResolver(), Settings.Global.DEVICE_NAME);
            options = new JSONObject()
                    .put("dir", data.getPath())
                    .put("state", new File(c.getNoBackupFilesDir(), "state").getPath())
                    .put("runtime", new File(c.getCacheDir(), "run").getPath())
                    .put("name", name == null || name.isEmpty() ? Build.MODEL : name)
                    .put("networks", new JSONArray())
                    .put("window", new File(c.getCacheDir(), "run/window").getPath()) // as in core.cpp
                    .put("inbox", new File(c.getNoBackupFilesDir(), "inbox").getPath())
                    .put("key", DeviceKey.get(new File(data, "key.wrapped")))
                    .toString();
        } catch (JSONException | ErrnoException e) {
            throw new RuntimeException(e);
        }
        System.loadLibrary("kothawoc");
        context = c; // others take it as a sign that they can call the core
        Calls.watch(c);
        c.registerReceiver(new Unplugged(), new IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY));
        Finder.loudness(c, false);
        // Opening the files can take a while. The window waits for it in sg_connect.
        setLanguage(c.getString(R.string.language));
        new Thread(() -> {
            String error = startCore(ascii(options));
            if (error != null)
                Log.e("kothawoc", error);
            follow(c); // the user may unlock it later
            NoteListener.again(c);
            NoteListener.look();
            Media.look();
        }, "start").start();
    }

    // C gets emoji in an encoding that Go does not know.
    private static String ascii(String json) {
        StringBuilder b = new StringBuilder();
        for (char c : json.toCharArray())
            b.append(c < 128 ? String.valueOf(c) : String.format("\\u%04x", (int) c));
        return b.toString();
    }

    /** Called by the core, from any thread, with an app.Note. */
    private static synchronized void showNote(byte[] json) throws JSONException {
        JSONObject n = new JSONObject(new String(json, StandardCharsets.UTF_8));
        NotificationManager m = context.getSystemService(NotificationManager.class);
        m.createNotificationChannel(new NotificationChannel("notes", context.getString(R.string.notes), NotificationManager.IMPORTANCE_DEFAULT));
        String text = n.optString("text"), id = n.optString("id");
        if (n.optBoolean("gone")) {
            m.cancel(id, 2);
            return;
        }
        Notification.Builder b = new Notification.Builder(context, "notes")
                .setSmallIcon(R.drawable.icon)
                .setContentTitle(n.optString("title"))
                .setContentText(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setContentIntent(PendingIntent.getActivity(context, 0, new Intent(context, MainActivity.class), PendingIntent.FLAG_IMMUTABLE))
                .setAutoCancel(true);
        if (n.has("from"))
            b.setSubText(n.optString("from"));
        // One with an id replaces the last with the same.
        m.notify(id, id.isEmpty() ? ++notes : 2, b.build());
    }

    /** Called by the core. Android lets programs in the background set the clipboard, but not read it. */
    private static void setClipboard(byte[] text) {
        String s = new String(text, StandardCharsets.UTF_8);
        new Handler(Looper.getMainLooper()).post(() ->
                context.getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("", s)));
    }

    /** Called by the core, with the path of a file that came from another device. */
    private static void saveDownload(byte[] path) throws IOException {
        File f = new File(new String(path, StandardCharsets.UTF_8));
        if (Build.VERSION.SDK_INT < 29) { // needs no permission here
            Files.move(f.toPath(), new File(context.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS), f.getName()).toPath(),
                    StandardCopyOption.REPLACE_EXISTING);
            return;
        }
        try {
            addDownload(f, f.getName());
        } catch (IOException | RuntimeException e) {
            // Its list can still have a file of that name that is long gone.
            String n = f.getName();
            int dot = n.lastIndexOf('.') > 0 ? n.lastIndexOf('.') : n.length();
            addDownload(f, n.substring(0, dot) + " " + System.currentTimeMillis() / 1000 + n.substring(dot));
        }
        f.delete();
    }

    private static void addDownload(File f, String name) throws IOException {
        ContentResolver r = context.getContentResolver();
        ContentValues v = new ContentValues();
        v.put(MediaStore.Downloads.DISPLAY_NAME, name);
        String type = URLConnection.guessContentTypeFromName(f.getName());
        v.put(MediaStore.Downloads.MIME_TYPE, type == null ? "application/octet-stream" : type);
        v.put(MediaStore.Downloads.IS_PENDING, 1);
        Uri u = r.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
        if (u == null)
            throw new IOException("no downloads");
        try (OutputStream out = r.openOutputStream(u)) {
            Files.copy(f.toPath(), out);
            v.clear();
            v.put(MediaStore.Downloads.IS_PENDING, 0);
            r.update(u, v, null, null);
        } catch (IOException | RuntimeException e) {
            r.delete(u, null, null);
            throw e;
        }
    }

    /** Tells the core the addresses on local networks. Go cannot find them on Android. */
    private static void follow(Context c) {
        // Not mobile data, and not a VPN.
        NetworkRequest local = new NetworkRequest.Builder()
                .removeCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
                .addTransportType(NetworkCapabilities.TRANSPORT_ETHERNET)
                .build();
        c.getSystemService(ConnectivityManager.class).registerNetworkCallback(local, new ConnectivityManager.NetworkCallback() {
            @Override
            public void onLinkPropertiesChanged(Network n, LinkProperties p) {
                networks.put(n, p);
                send();
            }

            @Override
            public void onLost(Network n) {
                networks.remove(n);
                send();
            }

            private void send() {
                JSONArray a = new JSONArray();
                for (LinkProperties p : networks.values())
                    for (LinkAddress l : p.getLinkAddresses())
                        a.put(l.getAddress().getHostAddress().replaceAll("%.*", "") + "/" + l.getPrefixLength());
                setNetworks(a.toString());
            }
        });
    }

    // After a crash Android makes the service again, and may not call onStartCommand then.
    @Override
    public void onCreate() {
        super.onCreate();
        shown = this;
        show();
        if (!off(this))
            startOnce(getApplicationContext());
    }

    @Override
    public int onStartCommand(Intent i, int flags, int id) {
        if (i != null && STOP.equals(i.getAction())) {
            try {
                offFile(this).createNewFile();
            } catch (IOException e) {
                Log.w("kothawoc", "it may start again", e);
            }
            // The window too, as it is of no use without this.
            for (ActivityManager.AppTask t : getSystemService(ActivityManager.class).getAppTasks())
                t.finishAndRemoveTask();
            stopForeground(STOP_FOREGROUND_REMOVE);
            stopSelf();
            // It may not start again for long, and nothing else would put these back.
            Finder.stop(this);
            Calls.loud(this);
            boolean running = started;
            new Thread(() -> {
                if (running) // or this process is only here to be told
                    stopCore();
                Process.killProcess(Process.myPid());
            }).start();
            return START_NOT_STICKY;
        }
        if (off(this)) {
            show(); // Android may want it first
            stopForeground(STOP_FOREGROUND_REMOVE);
            stopSelf();
            return START_NOT_STICKY;
        }
        if (i != null && LOOK.equals(i.getAction())) {
            PhoneData.look();
            return START_STICKY;
        }
        boolean sound = i != null && SOUND.equals(i.getAction()), screen = i != null && SCREEN.equals(i.getAction());
        soundGiven |= sound;
        screenGiven |= screen;
        show(); // Android wants this after each startForegroundService
        if (sound || screen) {
            MediaProjection p = getSystemService(MediaProjectionManager.class).getMediaProjection(Activity.RESULT_OK, i.getParcelableExtra(LEAVE));
            if (p == null) {
                projecting(sound, false);
                Screen.refused(getApplicationContext());
                return START_STICKY;
            }
            if (screen) {
                Screen.allow(getApplicationContext(), p);
                return START_STICKY;
            }
            Capture.allow(p);
            String device = i.getStringExtra(DEVICE);
            Context c = getApplicationContext();
            new Thread(() -> {
                try {
                    ShareActivity.ask(new JSONObject().put("do", "sound").put("action", "give").put("id", device));
                } catch (JSONException | IOException e) {
                    Capture.stop();
                    ShareActivity.say(c, e.getMessage());
                }
            }).start();
        }
        return START_STICKY; // makes the service again if Android had to stop it
    }

    /** Says whether the sound or the screen of this phone is given away, which Android wants to know. */
    static void projecting(boolean sound, boolean yes) {
        SyncService s = shown;
        if (sound)
            soundGiven = yes;
        else
            screenGiven = yes;
        if (s != null)
            new Handler(Looper.getMainLooper()).post(s::show);
    }

    /** Says whether the camera is on, which has to be told before. On the main thread. */
    static void filming(boolean yes) {
        SyncService s = shown;
        if (filming == yes || s == null)
            return;
        filming = yes;
        try {
            s.show();
        } catch (RuntimeException e) { // only while the app is in front
            filming = false;
            throw e;
        }
    }

    // Another language, perhaps.
    @Override
    public void onConfigurationChanged(android.content.res.Configuration c) {
        super.onConfigurationChanged(c);
        setLanguage(getString(R.string.language));
        if (!off(this))
            show();
    }

    private void show() {
        NotificationManager m = getSystemService(NotificationManager.class);
        m.createNotificationChannel(new NotificationChannel("run", getString(R.string.channel), NotificationManager.IMPORTANCE_LOW));
        Notification n = new Notification.Builder(this, "run")
                .setSmallIcon(R.drawable.icon)
                .setContentTitle(getString(filming ? R.string.filming : R.string.running))
                .setContentIntent(PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE))
                .addAction(new Notification.Action.Builder(null, getString(R.string.send_clip),
                        PendingIntent.getActivity(this, 0, new Intent(this, ShareActivity.class).setAction(ShareActivity.CLIP).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK), PendingIntent.FLAG_IMMUTABLE)).build())
                .addAction(new Notification.Action.Builder(null, getString(R.string.stop),
                        PendingIntent.getService(this, 0, new Intent(this, SyncService.class).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)).build())
                .setOngoing(true)
                .build();
        try {
            if (Build.VERSION.SDK_INT >= 29)
                startForeground(1, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE | (soundGiven || screenGiven ? ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION : 0)
                    | (filming && Build.VERSION.SDK_INT >= 30 ? ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA : 0));
            else
                startForeground(1, n);
        } catch (IllegalStateException e) { // since Android 12, if it was made again in the background
            Log.w("kothawoc", "not in the foreground", e);
        }
    }

    @Override
    public IBinder onBind(Intent i) {
        return null;
    }
}
