package io.github.kothawoc.app;

import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.media.projection.MediaProjectionConfig;
import android.media.projection.MediaProjectionManager;
import android.os.Build;
import android.os.Bundle;

import org.json.JSONObject;

/** Gets Android's leave to give the sound of this phone to a device, and begins. Has no window of its own. */
public class SoundActivity extends Activity {
    private static final String DEVICE = "device", SCREEN = "screen";

    /** screen says that the device sees the screen already and has asked for its sound. */
    static void start(Context c, String device, boolean screen) {
        c.startActivity(new Intent(c, SoundActivity.class).putExtra(DEVICE, device).putExtra(SCREEN, screen));
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (state != null)
            return; // it is asking already
        if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED)
            requestPermissions(new String[] {Manifest.permission.RECORD_AUDIO}, 1);
        else
            ask();
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] names, int[] results) {
        super.onRequestPermissionsResult(code, names, results);
        if (results.length > 0 && results[0] == PackageManager.PERMISSION_GRANTED) {
            ask();
            return;
        }
        ShareActivity.say(getApplicationContext(), getString(R.string.sound_refused));
        if (getIntent().getBooleanExtra(SCREEN, false))
            answer(false);
        else
            finish();
    }

    private void answer(boolean yes) {
        String device = getIntent().getStringExtra(DEVICE);
        Context c = getApplicationContext();
        new Thread(() -> {
            try {
                ShareActivity.ask(new JSONObject().put("do", "screen.answer").put("kind", "sound").put("id", device).put("yes", yes));
            } catch (Exception e) {
                ShareActivity.say(c, e.getMessage());
            }
        }).start();
        finish();
    }

    private void ask() {
        if (getIntent().getBooleanExtra(SCREEN, false)) { // its leave serves for the sound too
            answer(true);
            return;
        }
        MediaProjectionManager m = getSystemService(MediaProjectionManager.class);
        startActivityForResult(Build.VERSION.SDK_INT >= 34 // else it offers only one app, which has no sound
                ? m.createScreenCaptureIntent(MediaProjectionConfig.createConfigForDefaultDisplay()) : m.createScreenCaptureIntent(), 1);
    }

    @Override
    protected void onActivityResult(int code, int result, Intent data) {
        super.onActivityResult(code, result, data);
        if (result == RESULT_OK && data != null)
            startForegroundService(new Intent(this, SyncService.class).setAction(SyncService.SOUND)
                    .putExtra(SyncService.LEAVE, data).putExtra(SyncService.DEVICE, getIntent().getStringExtra(DEVICE)));
        finish();
    }
}
