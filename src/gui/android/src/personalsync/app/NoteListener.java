package personalsync.app;

import android.app.Notification;
import android.app.PendingIntent;
import android.app.RemoteInput;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.service.notification.NotificationListenerService;
import android.service.notification.StatusBarNotification;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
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

    /** Sends the list, if this runs. */
    static void look() {
        NoteListener n = running;
        if (n != null)
            n.soon();
    }

    @Override
    public void onListenerConnected() {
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
            for (StatusBarNotification n : getActiveNotifications())
                if (wanted(n))
                    l.put(describe(n));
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
                .put("time", n.getPostTime()).put("canReply", answer(n) != null);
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
        Notification.Action a = answer(found[0]);
        if (a == null)
            throw new Exception("that notification cannot be answered");
        Bundle b = new Bundle();
        for (RemoteInput i : a.getRemoteInputs())
            if (i.getAllowFreeFormInput())
                b.putCharSequence(i.getResultKey(), text);
        Intent fill = new Intent().addFlags(Intent.FLAG_RECEIVER_FOREGROUND);
        RemoteInput.addResultsToIntent(a.getRemoteInputs(), fill, b);
        try {
            a.actionIntent.send(l, 0, fill);
        } catch (PendingIntent.CanceledException e) {
            throw new Exception("that notification cannot be answered any more");
        }
    }
}
