package io.github.kothawoc.app;

import android.app.Activity;
import android.content.Intent;
import android.media.projection.MediaProjectionConfig;
import android.media.projection.MediaProjectionManager;
import android.os.Build;
import android.os.Bundle;

/** Gets Android's leave to show the screen of this phone to a device. Has no window of its own. */
public class ScreenActivity extends Activity {
    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (state != null)
            return; // it is asking already
        if (!Screen.asks(this)) { // an old notification
            finish();
            return;
        }
        MediaProjectionManager m = getSystemService(MediaProjectionManager.class);
        startActivityForResult(Build.VERSION.SDK_INT >= 34 // a single app could not be controlled
                ? m.createScreenCaptureIntent(MediaProjectionConfig.createConfigForDefaultDisplay()) : m.createScreenCaptureIntent(), 1);
    }

    @Override
    protected void onActivityResult(int code, int result, Intent data) {
        super.onActivityResult(code, result, data);
        if (result == RESULT_OK && data != null)
            startForegroundService(new Intent(this, SyncService.class).setAction(SyncService.SCREEN).putExtra(SyncService.LEAVE, data));
        else
            Screen.refused(getApplicationContext());
        finish();
    }
}
