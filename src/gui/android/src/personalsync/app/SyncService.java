package personalsync.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.os.Build;
import android.os.IBinder;
import android.os.Process;
import android.provider.Settings;
import android.system.ErrnoException;
import android.system.Os;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;

/** Keeps the core running while the window is closed. */
public class SyncService extends Service {
    private static final String STOP = "personalsync.app.STOP";

    // In gui/core/jni_android.c.
    private static native String startCore(String options);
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

    static void start(Context c) {
        c.startForegroundService(new Intent(c, SyncService.class));
        startOnce(c.getApplicationContext());
    }

    /** The core belongs to the process, not to one service or window. */
    private static synchronized void startOnce(Context c) {
        if (started)
            return;
        started = true;
        context = c;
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
                    .put("key", DeviceKey.get(new File(data, "key.wrapped")))
                    .toString();
        } catch (JSONException | ErrnoException e) {
            throw new RuntimeException(e);
        }
        System.loadLibrary("personalsync");
        // Opening the files can take a while. The window waits for it in sg_attach.
        new Thread(() -> {
            String error = startCore(ascii(options));
            if (error != null)
                Log.e("personalsync", error);
            follow(c); // the user may unlock it later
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

    // When the window is swiped away, Qt ends the process. Android makes the
    // service again in a new one, and may not call onStartCommand then.
    @Override
    public void onCreate() {
        super.onCreate();
        show();
        startOnce(getApplicationContext());
    }

    @Override
    public int onStartCommand(Intent i, int flags, int id) {
        if (i != null && STOP.equals(i.getAction())) {
            stopForeground(STOP_FOREGROUND_REMOVE);
            stopSelf();
            new Thread(() -> {
                stopCore();
                Process.killProcess(Process.myPid());
            }).start();
            return START_NOT_STICKY;
        }
        show(); // Android wants this after each startForegroundService
        return START_STICKY; // makes the service again if Android had to stop it
    }

    private void show() {
        NotificationManager m = getSystemService(NotificationManager.class);
        m.createNotificationChannel(new NotificationChannel("run", getString(R.string.channel), NotificationManager.IMPORTANCE_LOW));
        Notification n = new Notification.Builder(this, "run")
                .setSmallIcon(R.drawable.icon)
                .setContentTitle(getString(R.string.running))
                .setContentIntent(PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE))
                .addAction(new Notification.Action.Builder(null, getString(R.string.stop),
                        PendingIntent.getService(this, 0, new Intent(this, SyncService.class).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)).build())
                .setOngoing(true)
                .build();
        if (Build.VERSION.SDK_INT >= 29)
            startForeground(1, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE);
        else
            startForeground(1, n);
    }

    @Override
    public IBinder onBind(Intent i) {
        return null;
    }
}
