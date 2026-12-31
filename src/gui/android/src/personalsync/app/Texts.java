package personalsync.app;

import android.Manifest;
import android.content.ContentResolver;
import android.content.ContentUris;
import android.content.Context;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.graphics.ImageDecoder;
import android.net.Uri;
import android.provider.Telephony.Mms;
import android.provider.Telephony.Sms;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * Reads the text messages on this phone, and those with pictures or for several people (MMS). Who may have them is
 * decided in app/texts.go.
 */
class Texts {
    static final String[] PERMISSIONS = {Manifest.permission.READ_SMS, Manifest.permission.READ_CONTACTS};
    /** So many are looked through for the latest ones of each thread. */
    private static final int MOST_LOOKED_AT = 5000;
    private static final int PICTURE_SIDE = 1000;

    // From PduHeaders, which apps cannot use.
    private static final int SENT = 128, RECEIVED = 132, FROM = 137, TO = 151;
    private static final Uri PARTS = Uri.parse("content://mms/part");

    static boolean allowed(Context c) {
        for (String p : PERMISSIONS)
            if (c.checkSelfPermission(p) != PackageManager.PERMISSION_GRANTED)
                return false;
        return true;
    }

    private static void check(Context c) throws Exception {
        if (c.checkSelfPermission(Manifest.permission.READ_SMS) != PackageManager.PERMISSION_GRANTED)
            throw new Exception("Android does not allow that. Switch it off and on again in PersonalSync on the phone.");
    }

    static JSONArray read(Context c, String thread, long before, int most) throws Exception {
        check(c);
        ContentResolver r = c.getContentResolver();
        long until = before > 0 ? before : Long.MAX_VALUE;
        String only = thread.isEmpty() ? "" : " AND " + Sms.THREAD_ID + " = ?"; // the same name in both
        JSONArray out = new JSONArray();
        Names names = new Names(c);
        Set<Long> seen = new HashSet<>();
        try (Cursor sms = r.query(Sms.CONTENT_URI, new String[] {Sms._ID, Sms.THREAD_ID, Sms.ADDRESS, Sms.DATE, Sms.TYPE, Sms.READ, Sms.BODY},
                     Sms.TYPE + " <> " + Sms.MESSAGE_TYPE_DRAFT + " AND " + Sms.DATE + " <= ?" + only, args(until, thread), Sms.DATE + " DESC, " + Sms._ID + " DESC");
             Cursor mms = pictures(r, until, thread, only)) {
            if (sms == null)
                throw new Exception("Android did not answer");
            boolean s = sms.moveToNext(), m = mms != null && mms.moveToNext();
            for (int i = 0; i < MOST_LOOKED_AT && out.length() < most && (s || m); i++) {
                // The newer one of the two. MMS have seconds.
                boolean first = s && (!m || sms.getLong(3) >= mms.getLong(2) * 1000);
                if (!thread.isEmpty() || seen.add((first ? sms : mms).getLong(1)))
                    out.put(first ? one(sms, names) : one(r, mms, names));
                if (first)
                    s = sms.moveToNext();
                else
                    m = mms.moveToNext();
            }
        }
        return out;
    }

    private static String[] args(long until, String thread) {
        String u = Long.toString(until);
        return thread.isEmpty() ? new String[] {u} : new String[] {u, thread};
    }

    /** Null if this phone does not have them where Android has. */
    private static Cursor pictures(ContentResolver r, long until, String thread, String only) {
        try {
            return r.query(Mms.CONTENT_URI, new String[] {Mms._ID, Mms.THREAD_ID, Mms.DATE, Mms.MESSAGE_BOX, Mms.READ, Mms.SUBJECT},
                    Mms.MESSAGE_BOX + " <> " + Mms.MESSAGE_BOX_DRAFTS + " AND " + Mms.MESSAGE_TYPE + " IN (" + SENT + "," + RECEIVED + ") AND "
                            + Mms.DATE + " <= ?" + only, args(until / 1000, thread), Mms.DATE + " DESC, " + Mms._ID + " DESC");
        } catch (RuntimeException e) {
            Log.w("personalsync", "no picture messages", e);
            return null;
        }
    }

    private static JSONObject one(Cursor q, Names names) throws JSONException {
        String number = q.getString(2) == null ? "" : q.getString(2);
        int type = q.getInt(4);
        return names.group(q.getLong(1), new JSONObject().put("id", q.getString(0)).put("thread", q.getString(1)).put("number", number).put("name", names.of(number))
                .put("time", q.getLong(3)).put("mine", type != Sms.MESSAGE_TYPE_INBOX).put("failed", type == Sms.MESSAGE_TYPE_FAILED)
                .put("unread", type == Sms.MESSAGE_TYPE_INBOX && q.getInt(5) == 0).put("text", q.getString(6) == null ? "" : q.getString(6)));
    }

    private static JSONObject one(ContentResolver r, Cursor q, Names names) throws JSONException {
        long id = q.getLong(0);
        int box = q.getInt(3);
        boolean mine = box != Mms.MESSAGE_BOX_INBOX;
        StringBuilder text = new StringBuilder(q.getString(5) == null ? "" : utf8(q.getString(5)));
        JSONArray pictures = new JSONArray(), files = new JSONArray();
        try (Cursor p = r.query(PARTS, new String[] {"_id", "ct", "text", "cl", "name"}, "mid = ?", new String[] {Long.toString(id)}, "_id")) {
            while (p != null && p.moveToNext()) {
                String type = p.getString(1) == null ? "" : p.getString(1);
                if (type.equals("application/smil"))
                    continue; // how to lay out the others
                if (type.equals("text/plain")) {
                    if (p.getString(2) != null)
                        text.append(text.length() > 0 ? "\n" : "").append(p.getString(2));
                } else if (type.startsWith("image/")) {
                    pictures.put(p.getString(0));
                } else {
                    String name = p.getString(4) != null ? p.getString(4) : p.getString(3);
                    files.put(name == null || name.isEmpty() ? type : name);
                }
            }
        }
        String number = address(r, id, mine ? TO : FROM);
        return names.group(q.getLong(1), new JSONObject().put("id", "m" + id).put("thread", q.getString(1)).put("number", number).put("name", names.of(number))
                .put("time", q.getLong(2) * 1000).put("mine", mine).put("failed", box == Mms.MESSAGE_BOX_FAILED)
                .put("unread", !mine && q.getInt(4) == 0).put("text", text.toString())
                .put("pictures", pictures).put("files", files));
    }

    private static String address(ContentResolver r, long id, int type) {
        try (Cursor a = r.query(Uri.parse("content://mms/" + id + "/addr"), new String[] {"address"}, "type = " + type, null, null)) {
            String s = a != null && a.moveToFirst() ? a.getString(0) : null;
            return s == null || s.equals("insert-address-token") ? "" : s; // which stands for this phone
        }
    }

    /** Android keeps the bytes of a subject as if they were Latin-1. */
    private static String utf8(String s) {
        for (char c : s.toCharArray())
            if (c > 255)
                return s;
        return new String(s.getBytes(StandardCharsets.ISO_8859_1), StandardCharsets.UTF_8);
    }

    /** One of a message, made smaller, as a JPEG file in base64. */
    static String picture(Context c, String part) throws Exception {
        check(c);
        Uri u = ContentUris.withAppendedId(PARTS, Long.parseLong(part));
        return Thumb.of(c, ImageDecoder.decodeBitmap(ImageDecoder.createSource(c.getContentResolver(), u), (d, info, source) -> {
            int w = info.getSize().getWidth(), h = info.getSize().getHeight();
            float by = Math.min(1, (float) PICTURE_SIDE / Math.max(w, h));
            d.setTargetSize(Math.max(1, Math.round(w * by)), Math.max(1, Math.round(h * by)));
            d.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE);
        }), PICTURE_SIDE);
    }

    /** Knows who has a number, and who is in a thread. */
    private static class Names {
        private final Context c;
        private final Map<String, String> known = new HashMap<>();
        private final Map<Long, String> several = new HashMap<>(), groups = new HashMap<>();

        Names(Context c) {
            this.c = c;
            // The ids of the numbers in each thread, with spaces between them.
            try (Cursor q = c.getContentResolver().query(Uri.parse("content://mms-sms/conversations?simple=true"),
                    new String[] {"_id", "recipient_ids"}, "recipient_ids LIKE '% %'", null, null)) {
                while (q != null && q.moveToNext())
                    several.put(q.getLong(0), q.getString(1));
            } catch (RuntimeException e) {
                Log.w("personalsync", "no groups", e);
            }
        }

        String of(String number) {
            if (!known.containsKey(number))
                known.put(number, Calls.name(c, number));
            return known.get(number);
        }

        /** Adds who else is in the thread, if there is more than one. */
        JSONObject group(long thread, JSONObject o) throws JSONException {
            String ids = several.get(thread);
            if (ids == null)
                return o;
            if (!groups.containsKey(thread)) {
                List<String> l = new ArrayList<>();
                for (String id : ids.trim().split(" +")) {
                    try (Cursor q = c.getContentResolver().query(Uri.parse("content://mms-sms/canonical-address/" + id), null, null, null, null)) {
                        String number = q != null && q.moveToFirst() ? q.getString(0) : null;
                        if (number != null)
                            l.add(of(number).isEmpty() ? number : of(number));
                    } catch (RuntimeException e) {
                        Log.w("personalsync", "no number", e);
                    }
                }
                groups.put(thread, String.join(", ", l));
            }
            return o.put("group", groups.get(thread));
        }
    }
}
