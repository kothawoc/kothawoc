package io.github.kothawoc.app;

import android.Manifest;
import android.accounts.Account;
import android.accounts.AccountManager;
import android.content.ContentProviderOperation;
import android.content.ContentProviderResult;
import android.content.ContentResolver;
import android.content.ContentUris;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.content.res.AssetFileDescriptor;
import android.database.ContentObserver;
import android.database.Cursor;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.BatteryManager;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.provider.CalendarContract;
import android.provider.ContactsContract;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.TimeZone;

/**
 * Lets the core use Android's calendar and contacts. It only passes on queries and changes.
 * What they are for is decided in phone/, in Go.
 */
class PhoneData {
    static final String[] PERMISSIONS = {
        Manifest.permission.READ_CALENDAR, Manifest.permission.WRITE_CALENDAR,
        Manifest.permission.READ_CONTACTS, Manifest.permission.WRITE_CONTACTS,
    };
    private static final int LARGEST = 720; // of a picture, in pixels

    // In gui/core/jni_android.c.
    private static native void changed();

    private static boolean watching;

    static boolean allowed(Context c) {
        for (String p : PERMISSIONS)
            if (c.checkSelfPermission(p) != PackageManager.PERMISSION_GRANTED)
                return false;
        return true;
    }

    /** Makes the core look for changes, if it runs. */
    static void look() {
        if (SyncService.context() != null)
            changed();
    }

    /** Called by the core, from any thread. */
    static byte[] call(byte[] request) throws JSONException {
        JSONObject out = new JSONObject();
        try {
            Context c = SyncService.context();
            JSONObject r = new JSONObject(new String(request, StandardCharsets.UTF_8));
            switch (r.getString("do")) {
            case "open":
                open(c, out);
                break;
            case "close":
                AccountManager.get(c).removeAccountExplicitly(account(c));
                break;
            case "query":
                out.put("rows", query(c.getContentResolver(), r));
                break;
            case "apply":
                out.put("ids", apply(c.getContentResolver(), r));
                break;
            case "battery":
                battery(c, out);
                break;
            case "find":
                if (r.getString("action").equals("start"))
                    Finder.start(c, r.optString("text"));
                else
                    Finder.stop(c);
                break;
            case "text":
                Calls.text(c, r.getString("number"), r.getString("text"));
                break;
            case "texts":
                out.put("texts", Texts.read(c, r.getString("key"), r.getLong("before"), r.getInt("value")));
                break;
            case "text picture":
                out.put("photo", Texts.picture(c, r.getString("key")));
                break;
            case "capture":
                if (Build.VERSION.SDK_INT < 29)
                    throw new Exception("this version of Android cannot give its sound");
                if (r.getString("action").equals("start"))
                    out.put("fd", Capture.start());
                else if (r.getString("action").equals("stop"))
                    Capture.stop();
                break;
            case "screen":
                out.put("state", Screen.act(c, r.getString("action")));
                break;
            case "camera":
                out.put("state", Camera.act(c, r.getString("action")));
                break;
            case "clip":
                ClipPicture.set(c, Base64.decode(r.getString("text"), Base64.DEFAULT));
                break;
            case "media":
                Media.act(r.getString("action"), r.getString("key"), r.optInt("value"));
                break;
            case "hands":
                Hands.act(c, r, out);
                break;
            case "mirror":
                NoteListener.act(r.getString("action"), r.getString("key"), r.optString("text"));
                break;
            case "calls":
                Calls.act(c, r.getString("action"), r.optString("number"));
                break;
            case "photo":
                out.put("photo", photo(c.getContentResolver(), r.getLong("id")));
                break;
            }
        } catch (Exception e) {
            out = new JSONObject().put("error", e.getClass() == Exception.class ? e.getMessage() : e.toString());
        }
        return out.toString().getBytes(StandardCharsets.UTF_8);
    }

    private static void battery(Context c, JSONObject out) throws JSONException {
        Intent i = c.registerReceiver(null, new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
        if (i == null)
            return;
        int level = i.getIntExtra(BatteryManager.EXTRA_LEVEL, -1), scale = i.getIntExtra(BatteryManager.EXTRA_SCALE, 100);
        if (i.getBooleanExtra(BatteryManager.EXTRA_PRESENT, true) && level >= 0 && scale > 0)
            out.put("battery", new JSONObject().put("percent", level * 100 / scale).put("charging", i.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) != 0));
    }

    private static Account account(Context c) {
        // One from before the app was renamed stays, with all that is in it.
        Account[] there = AccountManager.get(c).getAccountsByType(c.getPackageName());
        return there.length > 0 ? there[0] : new Account(c.getString(R.string.app_name), c.getPackageName());
    }

    private static void open(Context c, JSONObject out) throws JSONException {
        Account a = account(c);
        boolean ok = allowed(c);
        if (ok) {
            AccountManager m = AccountManager.get(c);
            if (m.getAccountsByType(a.type).length == 0)
                m.addAccountExplicitly(a, null, null);
            watch(c.getContentResolver());
        }
        out.put("allowed", ok).put("zone", TimeZone.getDefault().getID()).put("account", a.name).put("type", a.type);
    }

    private static synchronized void watch(ContentResolver r) {
        if (watching)
            return;
        watching = true;
        ContentObserver o = new ContentObserver(new Handler(Looper.getMainLooper())) {
            @Override
            public void onChange(boolean self) {
                changed();
            }
        };
        r.registerContentObserver(CalendarContract.CONTENT_URI, true, o);
        r.registerContentObserver(ContactsContract.AUTHORITY_URI, true, o);
    }

    private static String[] strings(JSONArray a) throws JSONException {
        String[] out = new String[a == null ? 0 : a.length()];
        for (int i = 0; i < out.length; i++)
            out[i] = a.getString(i);
        return out;
    }

    private static JSONArray query(ContentResolver r, JSONObject q) throws JSONException {
        JSONArray rows = new JSONArray();
        try (Cursor c = r.query(Uri.parse(q.getString("uri")), strings(q.getJSONArray("columns")), q.getString("where"), strings(q.optJSONArray("args")), "_id")) {
            if (c == null)
                throw new IllegalStateException("no answer from " + q.getString("uri"));
            while (c.moveToNext()) {
                JSONObject row = new JSONObject();
                for (int i = 0; i < c.getColumnCount(); i++) {
                    if (c.getType(i) == Cursor.FIELD_TYPE_BLOB)
                        row.put(c.getColumnName(i), Base64.encodeToString(c.getBlob(i), Base64.NO_WRAP));
                    else if (!c.isNull(i))
                        row.put(c.getColumnName(i), c.getString(i));
                }
                rows.put(row);
            }
        }
        return rows;
    }

    private static JSONArray apply(ContentResolver r, JSONObject q) throws Exception {
        ArrayList<ContentProviderOperation> list = new ArrayList<>();
        JSONArray ops = q.getJSONArray("ops");
        for (int i = 0; i < ops.length(); i++) {
            JSONObject o = ops.getJSONObject(i);
            Uri uri = Uri.parse(o.getString("uri"));
            String what = o.getString("do");
            ContentProviderOperation.Builder b = what.equals("insert") ? ContentProviderOperation.newInsert(uri)
                    : what.equals("update") ? ContentProviderOperation.newUpdate(uri) : ContentProviderOperation.newDelete(uri);
            JSONObject values = o.optJSONObject("values");
            if (values != null) {
                for (Iterator<String> k = values.keys(); k.hasNext(); ) {
                    String name = k.next(), v = values.getString(name);
                    b.withValue(name, v.isEmpty() ? null : v);
                }
            }
            for (String name : strings(o.optJSONArray("empty")))
                b.withValue(name, "");
            JSONObject back = o.optJSONObject("back");
            if (back != null) {
                for (Iterator<String> k = back.keys(); k.hasNext(); ) {
                    String name = k.next();
                    b.withValueBackReference(name, back.getInt(name));
                }
            }
            if (o.has("photo"))
                b.withValue(ContactsContract.CommonDataKinds.Photo.PHOTO, smaller(Base64.decode(o.getString("photo"), Base64.DEFAULT)));
            if (o.has("where"))
                b.withSelection(o.getString("where"), strings(o.optJSONArray("args")));
            if (o.has("expect"))
                b.withExpectedCount(o.getInt("expect"));
            list.add(b.build());
        }
        JSONArray ids = new JSONArray();
        for (ContentProviderResult x : r.applyBatch(q.getString("authority"), list)) {
            String id = x.uri == null ? null : x.uri.getLastPathSegment();
            ids.put(id == null ? "" : id);
        }
        return ids;
    }

    /** Large pictures do not fit in one call. */
    private static byte[] smaller(byte[] b) {
        BitmapFactory.Options o = new BitmapFactory.Options();
        o.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(b, 0, b.length, o);
        int size = Math.max(o.outWidth, o.outHeight);
        if (size <= 0)
            return null; // not a picture
        if (size <= LARGEST && b.length < 200 << 10)
            return b;
        o.inJustDecodeBounds = false;
        o.inSampleSize = Math.max(1, Integer.highestOneBit(size / LARGEST));
        Bitmap p = BitmapFactory.decodeByteArray(b, 0, b.length, o);
        if (p == null)
            return null;
        float f = Math.min(1f, (float) LARGEST / Math.max(p.getWidth(), p.getHeight()));
        p = Bitmap.createScaledBitmap(p, Math.max(1, Math.round(p.getWidth() * f)), Math.max(1, Math.round(p.getHeight() * f)), true);
        ByteArrayOutputStream s = new ByteArrayOutputStream();
        p.compress(Bitmap.CompressFormat.JPEG, 85, s);
        return s.toByteArray();
    }

    private static String photo(ContentResolver r, long contact) throws IOException {
        Uri u = Uri.withAppendedPath(ContentUris.withAppendedId(ContactsContract.RawContacts.CONTENT_URI, contact),
                ContactsContract.RawContacts.DisplayPhoto.CONTENT_DIRECTORY);
        try (AssetFileDescriptor f = r.openAssetFileDescriptor(u, "r"); InputStream in = f.createInputStream()) {
            ByteArrayOutputStream s = new ByteArrayOutputStream();
            byte[] b = new byte[64 << 10];
            for (int n; (n = in.read(b)) > 0; )
                s.write(b, 0, n);
            return Base64.encodeToString(s.toByteArray(), Base64.NO_WRAP);
        }
    }
}
