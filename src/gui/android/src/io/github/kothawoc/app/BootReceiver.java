package io.github.kothawoc.app;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** Starts syncing after the phone starts, or after an update of the app. */
public class BootReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent i) {
        String a = i.getAction();
        if (SyncService.off(c))
            return;
        if (Intent.ACTION_BOOT_COMPLETED.equals(a) || Intent.ACTION_MY_PACKAGE_REPLACED.equals(a))
            SyncService.start(c);
    }
}
