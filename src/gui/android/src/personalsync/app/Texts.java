package personalsync.app;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.provider.Telephony.Sms;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;

/** Reads the text messages on this phone. Who may have them is decided in app/texts.go. */
class Texts {
    static final String[] PERMISSIONS = {Manifest.permission.READ_SMS, Manifest.permission.READ_CONTACTS};
    /** So many are looked through for the latest ones of each thread. */
    private static final int MOST_LOOKED_AT = 5000;

    static boolean allowed(Context c) {
        for (String p : PERMISSIONS)
            if (c.checkSelfPermission(p) != PackageManager.PERMISSION_GRANTED)
                return false;
        return true;
    }

    static JSONArray read(Context c, String thread, long before, int most) throws Exception {
        if (c.checkSelfPermission(Manifest.permission.READ_SMS) != PackageManager.PERMISSION_GRANTED)
            throw new Exception("Android does not allow that. Switch it off and on again in PersonalSync on the phone.");
        String[] columns = {Sms._ID, Sms.THREAD_ID, Sms.ADDRESS, Sms.DATE, Sms.TYPE, Sms.READ, Sms.BODY};
        String where = Sms.TYPE + " <> " + Sms.MESSAGE_TYPE_DRAFT + " AND " + Sms.DATE + " <= ?";
        String until = Long.toString(before > 0 ? before : Long.MAX_VALUE);
        String[] args = {until};
        if (!thread.isEmpty()) {
            where += " AND " + Sms.THREAD_ID + " = ?";
            args = new String[] {until, thread};
        }
        JSONArray out = new JSONArray();
        Map<String, String> names = new HashMap<>();
        Set<Long> seen = new HashSet<>();
        try (Cursor q = c.getContentResolver().query(Sms.CONTENT_URI, columns, where, args, Sms.DATE + " DESC, " + Sms._ID + " DESC")) {
            if (q == null)
                throw new Exception("Android did not answer");
            for (int i = 0; i < MOST_LOOKED_AT && out.length() < most && q.moveToNext(); i++)
                if (!thread.isEmpty() || seen.add(q.getLong(1)))
                    out.put(one(c, q, names));
        }
        return out;
    }

    private static JSONObject one(Context c, Cursor q, Map<String, String> names) throws JSONException {
        String number = q.getString(2) == null ? "" : q.getString(2);
        if (!names.containsKey(number))
            names.put(number, Calls.name(c, number));
        int type = q.getInt(4);
        return new JSONObject().put("id", q.getString(0)).put("thread", q.getString(1)).put("number", number).put("name", names.get(number))
                .put("time", q.getLong(3)).put("mine", type != Sms.MESSAGE_TYPE_INBOX).put("failed", type == Sms.MESSAGE_TYPE_FAILED)
                .put("unread", type == Sms.MESSAGE_TYPE_INBOX && q.getInt(5) == 0).put("text", q.getString(6) == null ? "" : q.getString(6));
    }
}
