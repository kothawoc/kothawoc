package io.github.kothawoc.app;

import android.accounts.AbstractAccountAuthenticator;
import android.accounts.Account;
import android.accounts.AccountAuthenticatorResponse;
import android.accounts.AccountManager;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.os.IBinder;

/**
 * The account that the calendars and contacts belong to. Android wants one for them. It has no
 * password, and is made by switching the feature on in the app.
 */
public class AccountService extends Service {
    @Override
    public IBinder onBind(Intent i) {
        return new Authenticator(this).getIBinder();
    }

    private static class Authenticator extends AbstractAccountAuthenticator {
        private final Context context;

        Authenticator(Context c) {
            super(c);
            context = c;
        }

        @Override
        public Bundle addAccount(AccountAuthenticatorResponse r, String type, String token, String[] features, Bundle o) {
            Bundle b = new Bundle(); // shows the app instead
            b.putParcelable(AccountManager.KEY_INTENT, new Intent(context, MainActivity.class));
            return b;
        }

        @Override
        public Bundle editProperties(AccountAuthenticatorResponse r, String type) {
            throw new UnsupportedOperationException();
        }

        @Override
        public Bundle confirmCredentials(AccountAuthenticatorResponse r, Account a, Bundle o) {
            return null;
        }

        @Override
        public Bundle getAuthToken(AccountAuthenticatorResponse r, Account a, String type, Bundle o) {
            throw new UnsupportedOperationException();
        }

        @Override
        public String getAuthTokenLabel(String type) {
            return null;
        }

        @Override
        public Bundle updateCredentials(AccountAuthenticatorResponse r, Account a, String type, Bundle o) {
            return null;
        }

        @Override
        public Bundle hasFeatures(AccountAuthenticatorResponse r, Account a, String[] features) {
            Bundle b = new Bundle();
            b.putBoolean(AccountManager.KEY_BOOLEAN_RESULT, false);
            return b;
        }
    }
}
