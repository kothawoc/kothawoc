package io.github.kothawoc.app;

import android.app.Activity;
import android.Manifest;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.PowerManager;
import android.os.Process;
import android.provider.DocumentsContract;
import android.provider.Settings;

import org.qtproject.qt.android.bindings.QtActivity;

/**
 * The window. The work is done by SyncService, which goes on without it. That and all else is in a process of its
 * own, as Qt ends this one when the window is swiped away. So nothing static is shared with the other classes.
 */
public class MainActivity extends QtActivity {
    private static MainActivity shown;

    @Override
    public void onCreate(Bundle state) {
        SyncService.begin(this);
        super.onCreate(state);
        shown = this;
        if (Build.VERSION.SDK_INT >= 33)
            requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 1);
    }

    @Override
    public void onDestroy() {
        // Qt would wait for its own thread, sometimes for ever, and the next window would never appear. Nothing else
        // is in this process, and requests to the core are written at once.
        Process.killProcess(Process.myPid());
        super.onDestroy();
    }

    /** Asks for the calendar and contacts, if that is still needed. */
    public static void askForPhone(Context c) {
        MainActivity a = shown;
        if (a != null && !PhoneData.allowed(c))
            a.runOnUiThread(() -> a.requestPermissions(PhoneData.PERMISSIONS, 2));
    }

    /** The same for notifications. Android wants that switched on in its settings. */
    public static void askForNotes(Context c) {
        if (!NoteListener.allowed(c))
            open(c, new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS));
    }

    /** The same for being controlled. */
    public static void askForHands(Context c) {
        open(c, new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS));
    }

    public static boolean mayUseHands(Context c) {
        return Hands.allowed(c);
    }

    /** Where apps that did not come from a store have to be allowed to ask for that. */
    // stayLit keeps the display on, while a screen is watched.
    public static void stayLit(Context c, boolean yes) {
        if (!(c instanceof Activity)) return;
        Activity a = (Activity) c;
        a.runOnUiThread(() -> {
            if (yes) a.getWindow().addFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
            else a.getWindow().clearFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        });
    }

    public static void openAppInfo(Context c) {
        open(c, new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + c.getPackageName())));
    }

    /** Begins to give the sound of this phone to a device. */
    public static void giveSound(Context c, String device) {
        MainActivity a = shown;
        if (a != null)
            SoundActivity.start(a, device, false);
    }

    /** Sets the language of notifications and the like. Empty is that of the system. */
    public static void setLanguage(Context c, String code) {
        if (Build.VERSION.SDK_INT >= 33)
            c.getSystemService(android.app.LocaleManager.class).setApplicationLocales(android.os.LocaleList.forLanguageTags(code));
    }

    /** The languages of the phone, whatever this app was given. */
    public static String systemLanguages(Context c) {
        if (Build.VERSION.SDK_INT >= 33)
            return c.getSystemService(android.app.LocaleManager.class).getSystemLocales().toLanguageTags();
        return android.os.LocaleList.getDefault().toLanguageTags();
    }

    /** Lets a device that sees the screen hear it too, once Android allows that. */
    public static void allowSound(Context c, String device) {
        MainActivity a = shown;
        if (a != null)
            SoundActivity.start(a, device, true);
    }

    /** The same for calls. */
    public static void askForCalls(Context c) {
        MainActivity a = shown;
        if (a != null && !Calls.allowed(c))
            a.runOnUiThread(() -> a.requestPermissions(Calls.PERMISSIONS, 3));
    }

    /** And for reading text messages. */
    public static void askForTexts(Context c) {
        MainActivity a = shown;
        if (a != null && !Texts.allowed(c))
            a.runOnUiThread(() -> a.requestPermissions(Texts.PERMISSIONS, 3));
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] names, int[] results) {
        super.onRequestPermissionsResult(code, names, results);
        if (code != 2 && code != 3)
            return;
        SyncService.look(this);
        // Android does not show the question again after two refusals.
        for (int i = 0; i < results.length; i++) {
            if (results[i] != PackageManager.PERMISSION_GRANTED && !shouldShowRequestPermissionRationale(names[i])) {
                open(this, new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName())));
                return;
            }
        }
    }

    @Override
    public void onResume() {
        super.onResume();
        SyncService.look(this); // it may be allowed now
    }

    public static void switchOff(Context c) {
        SyncService.stop(c);
    }

    /** Whether Android lets it use the network while the phone sleeps. */
    public static boolean mayStayAwake(Context c) {
        return c.getSystemService(PowerManager.class).isIgnoringBatteryOptimizations(c.getPackageName());
    }

    public static void askToStayAwake(Context c) {
        open(c, new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + c.getPackageName())));
    }

    public static void pickFiles(Context c, String device) {
        MainActivity a = shown;
        if (a != null)
            ShareActivity.pick(a, device);
    }

    /** Sends what was copied, if that is not text, which the window can see for itself. */
    public static void sendPasted(Context c, String device) {
        MainActivity a = shown;
        if (a != null)
            ShareActivity.clip(a, device);
    }

    /** Shows the synced folder in the system's file manager. */
    public static void openFiles(Context c) {
        open(c, new Intent(Intent.ACTION_VIEW)
                .setDataAndType(DocumentsContract.buildRootUri(SyncedFiles.AUTHORITY, SyncedFiles.ROOT), DocumentsContract.Root.MIME_TYPE_ITEM));
    }

    private static void open(Context c, Intent i) {
        try {
            c.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        } catch (android.content.ActivityNotFoundException e) {
            android.util.Log.w("kothawoc", "nothing can open this", e);
        }
    }
}
