package io.github.kothawoc.app;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import android.widget.Toast;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.List;

/** Gives files or text from another app to a device. Has no window of its own, only a list. */
public class ShareActivity extends Activity {
    private static final String PICK = "io.github.kothawoc.app.PICK", DEVICE = "device";
    static final String CLIP = "io.github.kothawoc.app.CLIP";

    private boolean wantsClip;
    private byte[] picture; // from the clipboard

    // In gui/core/jni_android.c.
    static native byte[] request(byte[] json);
    private static native byte[] sendFile(int fd, byte[] name, byte[] id);

    /** Lets the user choose files for a device. */
    static void pick(Context c, String device) {
        c.startActivity(new Intent(c, ShareActivity.class).setAction(PICK).putExtra(DEVICE, device));
    }

    /** Sends the clipboard to a device. */
    static void clip(Context c, String device) {
        c.startActivity(new Intent(c, ShareActivity.class).setAction(CLIP).putExtra(DEVICE, device));
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        SyncService.start(this);
        Intent i = getIntent();
        if (PICK.equals(i.getAction())) {
            if (state == null)
                startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                        .setType("*/*").putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true), 1);
            return;
        }
        if (CLIP.equals(i.getAction())) {
            wantsClip = true;
            return;
        }
        List<Uri> files = new ArrayList<>();
        if (Intent.ACTION_SEND_MULTIPLE.equals(i.getAction())) {
            List<?> l = i.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
            if (l != null)
                for (Object one : l)
                    if (one instanceof Uri)
                        files.add((Uri) one);
        } else {
            Object one = i.getParcelableExtra(Intent.EXTRA_STREAM); // other apps can put anything there
            if (one instanceof Uri)
                files.add((Uri) one);
        }
        CharSequence text = i.getCharSequenceExtra(Intent.EXTRA_TEXT);
        if (files.isEmpty() && text == null) {
            finish();
            return;
        }
        offer(files, text);
    }

    /** Android shows the clipboard only to the app in front, which is known from here on. */
    @Override
    public void onWindowFocusChanged(boolean has) {
        super.onWindowFocusChanged(has);
        if (!has || !wantsClip)
            return;
        wantsClip = false;
        ClipData d = getSystemService(ClipboardManager.class).getPrimaryClip();
        ClipData.Item i = d == null || d.getItemCount() == 0 ? null : d.getItemAt(0);
        CharSequence text = i == null ? null : i.getText();
        if (text != null && text.length() > 0) {
            clip(text);
            return;
        }
        // Reading it may take a while. This activity stays until then, or it would not be allowed any more.
        new Thread(() -> {
            String problem = getString(R.string.clip_empty);
            try {
                picture = i == null ? null : ClipPicture.get(this, i.getUri());
            } catch (Exception | OutOfMemoryError e) {
                if (e.getMessage() != null)
                    problem = e.getMessage();
            }
            String p = problem;
            runOnUiThread(() -> {
                if (isDestroyed())
                    return; // the next one does it
                if (picture == null) {
                    say(getApplicationContext(), p);
                    finish();
                } else {
                    clip("");
                }
            });
        }).start();
    }

    private void clip(CharSequence text) {
        String device = getIntent().getStringExtra(DEVICE);
        if (device == null) {
            offer(new ArrayList<>(), text);
            return;
        }
        send(device, new ArrayList<>(), text);
        finish();
    }

    private void offer(List<Uri> files, CharSequence text) {
        new Thread(() -> {
            try {
                JSONObject a = ask(new JSONObject().put("do", "state"));
                runOnUiThread(() -> choose(a, files, text));
            } catch (JSONException | IOException e) {
                say(getApplicationContext(), e.getMessage());
                finish();
            }
        }).start();
    }

    private void choose(JSONObject state, List<Uri> files, CharSequence text) {
        if (isFinishing() || isDestroyed()) // such as when the phone was turned: the next one asks again
            return;
        JSONArray devices = state.optJSONArray("devices");
        List<String> names = new ArrayList<>(), ids = new ArrayList<>();
        for (int n = 0; devices != null && n < devices.length(); n++) {
            JSONObject d = devices.optJSONObject(n);
            JSONArray via = d.optJSONArray("via");
            if (via == null || via.length() == 0)
                continue;
            names.add(d.optString("name"));
            ids.add(d.optString("id"));
        }
        AlertDialog.Builder b = new AlertDialog.Builder(this, android.R.style.Theme_DeviceDefault_Dialog_Alert)
                .setTitle(files.isEmpty() ? R.string.share_text : R.string.share_file)
                .setOnDismissListener(d -> finish());
        if (names.isEmpty())
            b.setMessage(R.string.share_none).setPositiveButton(android.R.string.ok, null);
        else
            b.setItems(names.toArray(new String[0]), (d, n) -> send(ids.get(n), files, text));
        b.show();
    }

    @Override
    protected void onActivityResult(int code, int result, Intent data) {
        super.onActivityResult(code, result, data);
        List<Uri> files = new ArrayList<>();
        if (result == RESULT_OK && data != null) {
            if (data.getClipData() != null)
                for (int n = 0; n < data.getClipData().getItemCount(); n++)
                    files.add(data.getClipData().getItemAt(n).getUri());
            else if (data.getData() != null)
                files.add(data.getData());
        }
        if (!files.isEmpty())
            send(getIntent().getStringExtra(DEVICE), files, null);
        finish();
    }

    private void send(String device, List<Uri> files, CharSequence text) {
        Context c = getApplicationContext();
        if (files.isEmpty()) {
            new Thread(() -> {
                try {
                    JSONObject r = new JSONObject().put("do", "clipboard.send").put("id", device);
                    ask(picture != null ? r.put("picture", Base64.encodeToString(picture, Base64.NO_WRAP)) : r.put("text", text.toString()));
                    say(c, c.getString(R.string.share_done));
                } catch (JSONException | IOException e) {
                    say(c, e.getMessage());
                }
            }).start();
            return;
        }
        // Open them now: the permission to do so ends with this activity.
        List<ParcelFileDescriptor> open = new ArrayList<>();
        List<String> names = new ArrayList<>();
        for (Uri u : files) {
            try {
                // Only what other apps give us, never our own private files.
                if (!"content".equals(u.getScheme()))
                    throw new IOException(u.getLastPathSegment());
                ParcelFileDescriptor p = c.getContentResolver().openFileDescriptor(u, "r");
                if (p == null)
                    throw new IOException(u.getLastPathSegment());
                open.add(p);
                names.add(name(c, u));
            } catch (IOException | RuntimeException e) { // the other app can throw anything
                say(c, c.getString(R.string.share_unreadable));
            }
        }
        say(c, c.getString(R.string.share_sending));
        new Thread(() -> {
            boolean good = !open.isEmpty();
            for (int n = 0; n < open.size(); n++) {
                byte[] problem;
                try {
                    problem = sendFile(whole(c, open.get(n)), names.get(n).getBytes(StandardCharsets.UTF_8), device.getBytes(StandardCharsets.UTF_8));
                } catch (IOException e) {
                    problem = e.toString().getBytes(StandardCharsets.UTF_8);
                }
                if (problem != null) {
                    good = false;
                    say(c, names.get(n) + ": " + new String(problem, StandardCharsets.UTF_8));
                }
            }
            if (good)
                say(c, c.getString(R.string.share_done));
        }).start();
    }

    /** Some apps give a stream without a size. That is saved first. */
    private static int whole(Context c, ParcelFileDescriptor p) throws IOException {
        if (p.getStatSize() >= 0)
            return p.detachFd();
        File f = File.createTempFile("share", null, c.getCacheDir());
        try (InputStream in = new ParcelFileDescriptor.AutoCloseInputStream(p)) {
            Files.copy(in, f.toPath(), StandardCopyOption.REPLACE_EXISTING);
            return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_ONLY).detachFd();
        } finally {
            f.delete(); // it can still be read
        }
    }

    private static String name(Context c, Uri u) {
        try (Cursor q = c.getContentResolver().query(u, new String[] {OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (q != null && q.moveToFirst() && q.getString(0) != null)
                return q.getString(0);
        } catch (RuntimeException e) {
            // some apps do not answer
        }
        String s = u.getLastPathSegment();
        return s == null ? "file" : s;
    }

    static JSONObject ask(JSONObject r) throws JSONException, IOException {
        byte[] b = request(r.toString().getBytes(StandardCharsets.UTF_8));
        JSONObject a = new JSONObject(b == null ? "{}" : new String(b, StandardCharsets.UTF_8));
        if (!a.optString("error").isEmpty())
            throw new IOException(a.optString("error"));
        JSONObject out = a.optJSONObject("result");
        return out == null ? new JSONObject() : out;
    }

    static void say(Context c, String text) {
        new Handler(Looper.getMainLooper()).post(() -> Toast.makeText(c, text, Toast.LENGTH_LONG).show());
    }
}
