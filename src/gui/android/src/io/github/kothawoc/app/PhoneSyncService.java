package io.github.kothawoc.app;

import android.accounts.Account;
import android.app.Service;
import android.content.AbstractThreadedSyncAdapter;
import android.content.ContentProviderClient;
import android.content.Intent;
import android.content.SyncResult;
import android.os.Bundle;
import android.os.IBinder;

/**
 * Tells Android that this account's calendars and contacts can be edited, as they are passed on.
 * SyncService does that. "Sync now" in the settings only makes it look.
 */
public class PhoneSyncService extends Service {
    @Override
    public IBinder onBind(Intent i) {
        return new AbstractThreadedSyncAdapter(this, true) {
            @Override
            public void onPerformSync(Account a, Bundle extras, String authority, ContentProviderClient c, SyncResult r) {
                PhoneData.look();
            }
        }.getSyncAdapterBinder();
    }

    /** One service cannot be for two tables. */
    public static class Contacts extends PhoneSyncService {
    }
}
