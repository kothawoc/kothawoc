package personalsync.app;

import android.Manifest;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.PowerManager;
import android.provider.DocumentsContract;
import android.provider.Settings;

import org.qtproject.qt.android.bindings.QtActivity;

/** The window. The work is done by SyncService, which goes on without it. */
public class MainActivity extends QtActivity {
    @Override
    public void onCreate(Bundle state) {
        SyncService.start(this);
        super.onCreate(state);
        if (Build.VERSION.SDK_INT >= 33)
            requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 1);
    }

    /** Whether Android lets it use the network while the phone sleeps. */
    public static boolean mayStayAwake(Context c) {
        return c.getSystemService(PowerManager.class).isIgnoringBatteryOptimizations(c.getPackageName());
    }

    public static void askToStayAwake(Context c) {
        open(c, new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + c.getPackageName())));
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
            android.util.Log.w("personalsync", "nothing can open this", e);
        }
    }
}
