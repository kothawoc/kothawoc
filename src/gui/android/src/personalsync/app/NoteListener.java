package personalsync.app;

import android.app.Notification;
import android.app.PendingIntent;
import android.app.RemoteInput;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.drawable.Icon;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.service.notification.NotificationListenerService;
import android.service.notification.StatusBarNotification;
import android.telecom.TelecomManager;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Tells the core what notifications there are. Android runs this only if the user has allowed it in the settings.
 * Who may see them is decided in app/mirror.go.
 */
public class NoteListener extends NotificationListenerService {
    private static volatile NoteListener running;
    private static final Handler main = new Handler(Looper.getMainLooper());
    private static final ExecutorService later = Executors.newSingleThreadExecutor();

    static boolean allowed(Context c) {
        String l = Settings.Secure.getString(c.getContentResolver(), "enabled_notification_listeners");
        return l != null && l.contains(new ComponentName(c, NoteListener.class).flattenToString());
    }

    /** After requestUnbind. */
    static void again(Context c) {
        if (running == null && allowed(c))
            requestRebind(new ComponentName(c, NoteListener.class));
    }

    /** Sends the list, if this runs. */
    static void look() {
        NoteListener n = running;
        if (n != null)
            n.soon();
    }

    @Override
    public void onListenerConnected() {
        if (SyncService.off(this)) { // Android starts this by itself
            requestUnbind();
            return;
        }
        running = this;
        Media.start(this);
        try {
            SyncService.start(this);
        } catch (RuntimeException e) { // not now, says Android; it comes with the next start
            android.util.Log.i("personalsync", "not started", e);
        }
        soon();
    }

    @Override
    public void onListenerDisconnected() {
        running = null;
        Media.stop();
    }

    @Override
    public void onNotificationPosted(StatusBarNotification n) {
        soon();
    }

    @Override
    public void onNotificationRemoved(StatusBarNotification n) {
        soon();
    }

    private Map<String, String> pictures = new HashMap<>(); // of those shown, by key and time

    // Apps often change them several times at once.
    private void soon() {
        main.removeCallbacksAndMessages(this);
        main.postDelayed(this::send, this, 300);
    }

    private void send() {
        if (running != this || SyncService.context() == null)
            return;
        JSONArray l = new JSONArray();
        try {
            Map<String, String> now = new HashMap<>();
            for (StatusBarNotification n : getActiveNotifications())
                if (wanted(n)) {
                    String id = n.getPostTime() + n.getKey(), art = pictures.get(id);
                    if (art == null)
                        art = picture(n);
                    now.put(id, art);
                    l.put(describe(n).put("art", art));
                }
            pictures = now;
        } catch (JSONException | RuntimeException e) {
            android.util.Log.w("personalsync", "notifications", e);
            return;
        }
        later.execute(() -> {
            try {
                ShareActivity.request(new JSONObject().put("do", "mirror.now").put("notes", l).toString().getBytes(StandardCharsets.UTF_8));
            } catch (JSONException e) {
                throw new RuntimeException(e);
            }
        });
    }

    private boolean wanted(StatusBarNotification n) {
        Notification x = n.getNotification();
        return !n.getPackageName().equals(getPackageName()) && !n.isOngoing()
                && (x.flags & Notification.FLAG_GROUP_SUMMARY) == 0
                && x.visibility != Notification.VISIBILITY_SECRET
                && !Notification.CATEGORY_CALL.equals(x.category) && !Notification.CATEGORY_TRANSPORT.equals(x.category);
    }

    /** What it shows large, or else next to the text, such as who wrote. */
    private String picture(StatusBarNotification n) {
        Bundle b = n.getNotification().extras;
        String s = "";
        try {
            Object large = b.get(Notification.EXTRA_PICTURE), icon = Build.VERSION.SDK_INT < 31 ? null : b.get(Notification.EXTRA_PICTURE_ICON);
            if (large instanceof Bitmap)
                s = Thumb.of(this, (Bitmap) large);
            if (s.isEmpty() && icon instanceof Icon)
                s = Thumb.of(this, (Icon) icon);
        } catch (RuntimeException e) { // what the app has put there cannot be read
            android.util.Log.i("personalsync", "picture", e);
        }
        return s.isEmpty() ? Thumb.of(this, n.getNotification().getLargeIcon()) : s;
    }

    private JSONObject describe(StatusBarNotification n) throws JSONException {
        Bundle b = n.getNotification().extras;
        CharSequence text = b.getCharSequence(Notification.EXTRA_BIG_TEXT);
        if (text == null)
            text = b.getCharSequence(Notification.EXTRA_TEXT);
        CharSequence title = b.getCharSequence(Notification.EXTRA_TITLE);
        String app = n.getPackageName();
        try {
            PackageManager m = getPackageManager();
            // Android hides many apps from this one, but their notifications have it.
            ApplicationInfo i = b.getParcelable("android.appInfo");
            app = m.getApplicationLabel(i != null ? i : m.getApplicationInfo(app, 0)).toString();
        } catch (PackageManager.NameNotFoundException e) {
            // Its name is good enough.
        }
        return new JSONObject().put("key", n.getKey()).put("app", app)
                .put("title", title == null ? "" : title.toString()).put("text", text == null ? "" : text.toString())
                .put("time", n.getPostTime()).put("canReply", answer(n) != null).put("buttons", buttons(this, n));
    }

    /** Those that can be pressed from elsewhere. */
    private static JSONArray buttons(Context c, StatusBarNotification n) {
        JSONArray l = new JSONArray();
        if (dialer(c, n))
            return l;
        Notification.Action[] all = n.getNotification().actions;
        if (all != null)
            for (Notification.Action a : all)
                if (l.length() < 3 && pressable(a))
                    l.put(label(a));
        return l;
    }

    /** Its buttons make calls, which is allowed separately. */
    private static boolean dialer(Context c, StatusBarNotification n) {
        TelecomManager t = c.getSystemService(TelecomManager.class);
        return Notification.CATEGORY_MISSED_CALL.equals(n.getNotification().category)
                || t != null && n.getPackageName().equals(t.getDefaultDialerPackage());
    }

    private static boolean pressable(Notification.Action a) {
        if (a.actionIntent == null || label(a).isEmpty() || a.getRemoteInputs() != null && a.getRemoteInputs().length > 0)
            return false;
        // Not what asks for the phone to be unlocked, nor what opens the app there.
        return Build.VERSION.SDK_INT < 31 || !a.isAuthenticationRequired() && !a.actionIntent.isActivity();
    }

    private static String label(Notification.Action a) {
        String s = a.title == null ? "" : a.title.toString().replaceAll("\\p{C}|\\s+", " ").trim();
        return s.length() > 40 ? s.substring(0, 40).trim() : s;
    }

    private static Notification.Action answer(StatusBarNotification n) {
        Notification.Action[] all = n.getNotification().actions;
        if (all != null)
            for (Notification.Action a : all)
                if (a.getRemoteInputs() != null)
                    for (RemoteInput i : a.getRemoteInputs())
                        if (i.getAllowFreeFormInput())
                            return a;
        return null;
    }

    /** Called by the core, by way of PhoneData. */
    static void act(String action, String key, String text) throws Exception {
        NoteListener l = running;
        if (l == null)
            throw new Exception("Android does not allow that. Switch it off and on again in PersonalSync on the phone.");
        StatusBarNotification[] found = l.getActiveNotifications(new String[] {key});
        if (found == null || found.length == 0)
            throw new Exception("that notification is gone");
        if (action.equals("dismiss")) {
            l.cancelNotification(key);
            return;
        }
        if (action.equals("press")) {
            // By its label: the app may have changed them meanwhile.
            Notification.Action[] all = found[0].getNotification().actions;
            if (all != null && !dialer(l, found[0]))
                for (Notification.Action a : all)
                    if (pressable(a) && label(a).equals(text)) {
                        try {
                            a.actionIntent.send();
                        } catch (PendingIntent.CanceledException e) {
                            throw new Exception("that button does nothing any more");
                        }
                        return;
                    }
            throw new Exception("that notification has changed");
        }
        Notification.Action a = answer(found[0]);
        if (a == null)
            throw new Exception("that notification cannot be replied to");
        Bundle b = new Bundle();
        for (RemoteInput i : a.getRemoteInputs())
            if (i.getAllowFreeFormInput())
                b.putCharSequence(i.getResultKey(), text);
        Intent fill = new Intent().addFlags(Intent.FLAG_RECEIVER_FOREGROUND);
        RemoteInput.addResultsToIntent(a.getRemoteInputs(), fill, b);
        try {
            a.actionIntent.send(l, 0, fill);
        } catch (PendingIntent.CanceledException e) {
            throw new Exception("that notification cannot be replied to any more");
        }
    }
}
