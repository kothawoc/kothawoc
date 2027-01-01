package io.github.kothawoc.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.projection.MediaProjection;
import android.os.Handler;
import android.os.Looper;
import android.util.DisplayMetrics;
import android.view.Display;
import android.view.Surface;

/** The picture of this phone's screen, while Android allows it. When it begins and ends is decided in gui/core/pictures_android.go. */
class Screen {
    private static final int LONGEST = 1920; // more is not sent
    private static final Handler main = new Handler(Looper.getMainLooper());
    private static final String NOTE = "screen";

    private static String state = "off"; // or "asks", "refused", "on"
    private static volatile MediaProjection leave;
    private static VirtualDisplay shown;
    private static int width, height;

    // In gui/core/pictures_android.c. It ends the last surface; with 0 there is no new one.
    private static native Surface surface(int w, int h);

    private static final DisplayManager.DisplayListener turned = new DisplayManager.DisplayListener() {
        @Override
        public void onDisplayChanged(int id) {
            if (id == Display.DEFAULT_DISPLAY)
                fit();
        }

        @Override
        public void onDisplayAdded(int id) {}

        @Override
        public void onDisplayRemoved(int id) {}
    };

    /** Called by the core, by way of PhoneData. */
    static synchronized String act(Context c, String action) {
        if (action.equals("ask") && !state.equals("on")) {
            state = "asks";
            ask(c);
        } else if (action.equals("stop")) {
            stop();
        }
        return state;
    }

    // Android lets an app open something only if it is in front, or if the user allowed it to control the phone.
    // Otherwise the user has to touch a notification.
    private static void ask(Context c) {
        Intent i = new Intent(c, ScreenActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        NotificationManager m = c.getSystemService(NotificationManager.class);
        m.createNotificationChannel(new NotificationChannel("asks", c.getString(R.string.asks), NotificationManager.IMPORTANCE_HIGH));
        m.notify(NOTE, 3, new Notification.Builder(c, "asks")
                .setSmallIcon(R.drawable.icon)
                .setContentTitle(c.getString(R.string.screen_wanted))
                .setContentText(c.getString(R.string.screen_touch))
                .setContentIntent(PendingIntent.getActivity(c, 0, i, PendingIntent.FLAG_IMMUTABLE))
                .setAutoCancel(true)
                .build());
        main.post(() -> {
            if (!Hands.open(i))
                c.startActivity(i); // Android ignores it if the window is not in front
        });
    }

    /** Whether somebody waits for an answer. The notification has done its work then. */
    static synchronized boolean asks(Context c) {
        c.getSystemService(NotificationManager.class).cancel(NOTE, 3);
        return state.equals("asks");
    }

    /** What Android allowed, for its sound, or null. */
    static MediaProjection leave() {
        return leave;
    }

    static synchronized void refused(Context c) {
        if (state.equals("asks"))
            state = "refused";
        c.getSystemService(NotificationManager.class).cancel(NOTE, 3);
    }

    static synchronized void allow(Context c, MediaProjection p) {
        c.getSystemService(NotificationManager.class).cancel(NOTE, 3);
        if (!state.equals("asks")) { // nobody waits for it any more
            p.stop();
            SyncService.projecting(false, false);
            return;
        }
        p.registerCallback(new MediaProjection.Callback() {
            @Override
            public void onStop() {
                synchronized (Screen.class) {
                    if (leave == p)
                        stop();
                }
            }
        }, main);
        leave = p;
        DisplayMetrics m = size(c);
        try {
            shown = p.createVirtualDisplay("Kothawoc", width, height, m.densityDpi, DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                    surface(width, height), null, null);
        } catch (RuntimeException e) {
            stop();
            state = "refused";
            return;
        }
        c.getSystemService(DisplayManager.class).registerDisplayListener(turned, main);
        state = "on";
    }

    private static DisplayMetrics size(Context c) {
        DisplayMetrics m = new DisplayMetrics();
        c.getSystemService(DisplayManager.class).getDisplay(Display.DEFAULT_DISPLAY).getRealMetrics(m);
        int longest = Math.max(m.widthPixels, m.heightPixels), most = Math.min(longest, LONGEST);
        width = Math.max(1, m.widthPixels * most / longest);
        height = Math.max(1, m.heightPixels * most / longest);
        return m;
    }

    private static synchronized void fit() {
        if (shown == null)
            return;
        int w = width, h = height;
        DisplayMetrics m = size(SyncService.context());
        if (w == width && h == height)
            return;
        shown.setSurface(null);
        shown.resize(width, height, m.densityDpi);
        shown.setSurface(surface(width, height));
    }

    private static synchronized void stop() {
        MediaProjection p = leave;
        Context c = SyncService.context();
        leave = null;
        state = "off";
        if (shown != null) {
            c.getSystemService(DisplayManager.class).unregisterDisplayListener(turned);
            shown.release();
            shown = null;
        }
        surface(0, 0);
        c.getSystemService(NotificationManager.class).cancel(NOTE, 3);
        if (p != null) {
            p.stop();
            SyncService.projecting(false, false);
        }
    }
}
