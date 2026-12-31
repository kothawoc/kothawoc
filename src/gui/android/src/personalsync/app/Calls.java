package personalsync.app;

import android.Manifest;
import android.annotation.SuppressLint;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.media.AudioManager;
import android.net.Uri;
import android.os.Bundle;
import android.provider.ContactsContract.PhoneLookup;
import android.telecom.TelecomManager;
import android.telephony.TelephonyManager;

import org.json.JSONException;
import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** Tells the core about calls, and does what it says. Who may know and do that is decided in app/call.go. */
class Calls extends BroadcastReceiver {
    static final String[] PERMISSIONS = {
        Manifest.permission.READ_PHONE_STATE, Manifest.permission.ANSWER_PHONE_CALLS, Manifest.permission.CALL_PHONE,
        Manifest.permission.READ_CALL_LOG, // for the number
        Manifest.permission.READ_CONTACTS, // for the name
    };
    private static final String MUTED = "muted";
    // The core may still be starting. One after the other, to keep the order.
    private static final ExecutorService later = Executors.newSingleThreadExecutor();

    static boolean allowed(Context c) {
        for (String p : PERMISSIONS)
            if (c.checkSelfPermission(p) != PackageManager.PERMISSION_GRANTED)
                return false;
        return true;
    }

    /** Android sends this only if and when it is allowed. */
    static void watch(Context c) {
        if (!has(c))
            return;
        loud(c); // if it was stopped during a call
        c.registerReceiver(new Calls(), new IntentFilter(TelephonyManager.ACTION_PHONE_STATE_CHANGED));
    }

    private static boolean has(Context c) {
        return c.getPackageManager().hasSystemFeature(PackageManager.FEATURE_TELEPHONY);
    }

    @Override
    public void onReceive(Context c, Intent i) {
        String state = i.getStringExtra(TelephonyManager.EXTRA_STATE);
        String number = i.getStringExtra(TelephonyManager.EXTRA_INCOMING_NUMBER);
        String phase = TelephonyManager.EXTRA_STATE_RINGING.equals(state) ? "ringing"
                : TelephonyManager.EXTRA_STATE_OFFHOOK.equals(state) ? "active" : "";
        if (!phase.equals("ringing"))
            loud(c);
        later.execute(() -> {
            try {
                ShareActivity.request(new JSONObject().put("do", "call.now").put("phase", phase)
                        .put("number", number == null ? "" : number).put("name", name(c, number))
                        .toString().getBytes(StandardCharsets.UTF_8));
            } catch (JSONException e) {
                throw new RuntimeException(e);
            }
        });
    }

    private static String name(Context c, String number) {
        if (number == null || number.isEmpty() || c.checkSelfPermission(Manifest.permission.READ_CONTACTS) != PackageManager.PERMISSION_GRANTED)
            return "";
        Uri u = Uri.withAppendedPath(PhoneLookup.CONTENT_FILTER_URI, Uri.encode(number));
        try (Cursor q = c.getContentResolver().query(u, new String[] {PhoneLookup.DISPLAY_NAME}, null, null, null)) {
            return q != null && q.moveToFirst() && q.getString(0) != null ? q.getString(0) : "";
        } catch (RuntimeException e) {
            return "";
        }
    }

    /** Called by the core, by way of PhoneData. An empty action only finds out whether this is a phone. */
    @SuppressLint("MissingPermission") // it throws then
    @SuppressWarnings("deprecation") // there is nothing else for apps that are not the phone app
    static void act(Context c, String action, String number) throws Exception {
        if (!has(c))
            throw new Exception("this device makes no calls");
        TelecomManager t = c.getSystemService(TelecomManager.class);
        try {
            switch (action) {
            case "answer":
                t.acceptRingingCall();
                break;
            case "reject":
            case "end":
                if (!t.endCall())
                    throw new Exception("there is no call that can be ended");
                break;
            case "mute":
                mute(c);
                break;
            case "dial":
                t.placeCall(Uri.fromParts("tel", number, null), new Bundle());
                break;
            }
        } catch (SecurityException e) {
            throw new Exception("Android does not allow that. Switch it off and on again in PersonalSync on the phone.");
        }
    }

    private static SharedPreferences kept(Context c) {
        return c.getSharedPreferences("calls", Context.MODE_PRIVATE);
    }

    // Only the phone app can silence one call, so this is for all until this one is over.
    private static void mute(Context c) {
        AudioManager a = c.getSystemService(AudioManager.class);
        if (a.isStreamMute(AudioManager.STREAM_RING))
            return; // by the user
        kept(c).edit().putBoolean(MUTED, true).commit();
        a.adjustStreamVolume(AudioManager.STREAM_RING, AudioManager.ADJUST_MUTE, 0);
    }

    private static void loud(Context c) {
        if (!kept(c).getBoolean(MUTED, false))
            return;
        c.getSystemService(AudioManager.class).adjustStreamVolume(AudioManager.STREAM_RING, AudioManager.ADJUST_UNMUTE, 0);
        kept(c).edit().remove(MUTED).apply();
    }
}
