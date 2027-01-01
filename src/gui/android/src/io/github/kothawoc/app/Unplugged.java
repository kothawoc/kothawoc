package io.github.kothawoc.app;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

import java.nio.charset.StandardCharsets;

/** Stops the sound of another device when headphones are unplugged, so that it does not go on aloud. */
class Unplugged extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent i) {
        new Thread(() -> ShareActivity.request("{\"do\":\"sound\",\"action\":\"quiet\"}".getBytes(StandardCharsets.UTF_8))).start();
    }
}
