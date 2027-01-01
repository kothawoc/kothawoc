package io.github.kothawoc.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.media.AudioAttributes;
import android.media.AudioManager;
import android.media.MediaPlayer;
import android.media.RingtoneManager;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;

/** Makes a noise until the phone is found. It is an alarm, so it can also be heard when the phone is silent. */
public class Finder extends BroadcastReceiver {
    private static final long LONGEST = 2 * 60 * 1000;
    private static final Handler main = new Handler(Looper.getMainLooper());
    private static final Runnable enough = () -> stop(SyncService.context());
    private static MediaPlayer player;

    /** The button of the notification. */
    @Override
    public void onReceive(Context c, Intent i) {
        stop(c);
    }

    /** Called by the core, by way of PhoneData. */
    static synchronized void start(Context c, String by) throws Exception {
        if (player != null)
            return;
        loudness(c, true);
        MediaPlayer p = new MediaPlayer();
        try {
            p.setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_ALARM).build());
            Uri u = RingtoneManager.getActualDefaultRingtoneUri(c, RingtoneManager.TYPE_RINGTONE);
            if (u == null)
                u = RingtoneManager.getValidRingtoneUri(c);
            p.setDataSource(c, u);
            p.setLooping(true);
            p.prepare();
            p.start();
        } catch (Exception e) {
            p.release();
            loudness(c, false);
            throw new Exception("it has no sound to play");
        }
        player = p;
        main.postDelayed(enough, LONGEST);
        NotificationManager m = c.getSystemService(NotificationManager.class);
        m.createNotificationChannel(new NotificationChannel("find", c.getString(R.string.find), NotificationManager.IMPORTANCE_HIGH));
        PendingIntent found = PendingIntent.getBroadcast(c, 0, new Intent(c, Finder.class), PendingIntent.FLAG_IMMUTABLE);
        m.notify("find", 3, new Notification.Builder(c, "find")
                .setSmallIcon(R.drawable.icon)
                .setContentTitle(c.getString(R.string.finding, by))
                .setContentIntent(found)
                .setDeleteIntent(found)
                .addAction(new Notification.Action.Builder(null, c.getString(R.string.found), found).build())
                .setAutoCancel(true)
                .build());
    }

    static synchronized void stop(Context c) {
        main.removeCallbacks(enough);
        if (player != null) {
            player.release();
            player = null;
        }
        loudness(c, false);
        c.getSystemService(NotificationManager.class).cancel("find", 3);
    }

    // Makes alarms loud, or as they were. That is kept, as the app may be stopped meanwhile.
    static void loudness(Context c, boolean loud) {
        AudioManager a = c.getSystemService(AudioManager.class);
        SharedPreferences k = c.getSharedPreferences("find", Context.MODE_PRIVATE);
        int old = k.getInt("volume", -1);
        if (loud) {
            if (old < 0)
                k.edit().putInt("volume", a.getStreamVolume(AudioManager.STREAM_ALARM)).commit();
            a.setStreamVolume(AudioManager.STREAM_ALARM, a.getStreamMaxVolume(AudioManager.STREAM_ALARM), 0);
        } else if (old >= 0) {
            try {
                a.setStreamVolume(AudioManager.STREAM_ALARM, old, 0);
            } catch (SecurityException e) { // Android may refuse it while "do not disturb" is on
                android.util.Log.w("kothawoc", "still loud", e);
                return; // the next start tries again
            }
            k.edit().remove("volume").apply();
        }
    }
}
