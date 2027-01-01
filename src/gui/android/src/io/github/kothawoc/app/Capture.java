package io.github.kothawoc.app;

import android.Manifest;
import android.annotation.SuppressLint;
import android.content.pm.PackageManager;
import android.media.AudioAttributes;
import android.media.AudioFormat;
import android.media.AudioPlaybackCaptureConfiguration;
import android.media.AudioRecord;
import android.media.projection.MediaProjection;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;

import java.io.IOException;
import java.io.OutputStream;

/** The sound of the apps on this phone, while Android allows it. It never uses the microphone. */
class Capture {
    private static final int RATE = 48000;
    private static final long KEEP = 70 * 1000; // for a link that comes back; see soundWait in app/sound.go
    private static final Handler main = new Handler(Looper.getMainLooper());
    private static final Runnable over = Capture::stop;
    private static MediaProjection leave;
    private static int readers; // the last one may end only after the next has begun

    static synchronized void allow(MediaProjection p) {
        stop();
        SyncService.projecting(true, true); // stop() may have said no, and Android would end the new one too
        leave = p;
        p.registerCallback(new MediaProjection.Callback() {
            @Override
            public void onStop() {
                synchronized (Capture.class) {
                    if (leave != p)
                        return;
                    leave = null;
                }
                SyncService.projecting(true, false);
            }
        }, main);
        main.postDelayed(over, KEEP);
    }

    static synchronized void stop() {
        main.removeCallbacks(over);
        MediaProjection p = leave;
        leave = null;
        if (p != null) {
            p.stop();
            SyncService.projecting(true, false);
        }
    }

    /** Returns a file from which the core reads samples of 16 bits, until it closes that. */
    @SuppressLint("MissingPermission") // SoundActivity has asked
    static synchronized int start() throws Exception {
        // The same leave serves for the screen and its sound. Android gives only one.
        MediaProjection p = leave != null ? leave : Screen.leave();
        if (p == null)
            throw new Exception("Android asks first: begin it on the phone");
        if (SyncService.context().checkSelfPermission(Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED)
            throw new Exception("Android does not allow it");
        main.removeCallbacks(over);
        AudioFormat f = new AudioFormat.Builder().setEncoding(AudioFormat.ENCODING_PCM_16BIT).setSampleRate(RATE)
                .setChannelMask(AudioFormat.CHANNEL_IN_STEREO).build();
        AudioRecord r = new AudioRecord.Builder().setAudioFormat(f)
                .setBufferSizeInBytes(4 * AudioRecord.getMinBufferSize(RATE, AudioFormat.CHANNEL_IN_STEREO, AudioFormat.ENCODING_PCM_16BIT))
                .setAudioPlaybackCaptureConfig(new AudioPlaybackCaptureConfiguration.Builder(p)
                        .addMatchingUsage(AudioAttributes.USAGE_MEDIA).addMatchingUsage(AudioAttributes.USAGE_GAME)
                        .addMatchingUsage(AudioAttributes.USAGE_UNKNOWN).build())
                .build();
        ParcelFileDescriptor[] pipe = ParcelFileDescriptor.createPipe();
        r.startRecording();
        readers++;
        new Thread(() -> {
            byte[] b = new byte[RATE / 50 * 4]; // 20 ms
            try (OutputStream out = new ParcelFileDescriptor.AutoCloseOutputStream(pipe[1])) {
                while (allowed(p)) {
                    int n = r.read(b, 0, b.length);
                    if (n <= 0)
                        break;
                    out.write(b, 0, n);
                }
            } catch (IOException e) {
                // The core has closed it.
            }
            r.release();
            synchronized (Capture.class) {
                if (--readers == 0 && leave == p)
                    main.postDelayed(over, KEEP);
            }
        }, "sound").start();
        return pipe[0].detachFd();
    }

    private static synchronized boolean allowed(MediaProjection p) {
        return leave == p || Screen.leave() == p;
    }
}
