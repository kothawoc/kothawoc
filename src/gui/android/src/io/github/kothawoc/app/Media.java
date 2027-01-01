package io.github.kothawoc.app;

import android.content.ComponentName;
import android.content.Context;
import android.content.pm.PackageManager;
import android.database.ContentObserver;
import android.media.MediaMetadata;
import android.media.session.MediaController;
import android.media.session.MediaSessionManager;
import android.media.session.PlaybackState;
import android.os.SystemClock;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** Tells the core what plays, and controls it. Android allows that with the notifications. See app/media.go. */
class Media extends MediaController.Callback implements MediaSessionManager.OnActiveSessionsChangedListener {
    private static final Handler main = new Handler(Looper.getMainLooper());
    private static final ExecutorService later = Executors.newSingleThreadExecutor();
    private static volatile Media running;

    private final Context context;
    private final MediaSessionManager manager;
    private volatile Map<String, MediaController> players = Collections.emptyMap(); // by package

    // onAudioInfoChanged is not called for the volume of the phone itself.
    private final ContentObserver volume = new ContentObserver(main) {
        @Override
        public void onChange(boolean self) {
            soon();
        }
    };

    private Media(Context c) {
        context = c;
        manager = c.getSystemService(MediaSessionManager.class);
    }

    /** On the main thread, like all that Android says here. */
    static void start(Context c) {
        stop();
        Media m = new Media(c);
        ComponentName n = new ComponentName(c, NoteListener.class);
        try {
            m.manager.addOnActiveSessionsChangedListener(m, n, main);
            running = m;
            c.getContentResolver().registerContentObserver(Settings.System.CONTENT_URI, true, m.volume);
            m.onActiveSessionsChanged(m.manager.getActiveSessions(n));
        } catch (SecurityException e) {
            android.util.Log.w("kothawoc", "players", e);
        }
    }

    static void stop() {
        Media m = running;
        if (m == null)
            return;
        running = null;
        m.context.getContentResolver().unregisterContentObserver(m.volume);
        m.manager.removeOnActiveSessionsChangedListener(m);
        for (MediaController p : m.players.values())
            p.unregisterCallback(m);
    }

    static void look() {
        Media m = running;
        if (m != null)
            m.soon();
    }

    @Override
    public void onActiveSessionsChanged(List<MediaController> l) {
        for (MediaController p : players.values())
            p.unregisterCallback(this);
        Map<String, MediaController> now = new LinkedHashMap<>();
        if (l != null)
            for (MediaController p : l)
                if (!elsewhere(p.getPackageName()) && now.putIfAbsent(p.getPackageName(), p) == null)
                    p.registerCallback(this, main);
        players = now;
        soon();
    }

    /**
     * KDE Connect shows the players of a computer as if they were on the phone.
     * Passed on, their volume would be set where it came from.
     */
    private boolean elsewhere(String name) {
        return name.startsWith("org.kde.kdeconnect") || name.equals(context.getPackageName());
    }

    @Override
    public void onPlaybackStateChanged(PlaybackState s) {
        soon();
    }

    @Override
    public void onMetadataChanged(MediaMetadata m) {
        soon();
    }

    @Override
    public void onAudioInfoChanged(MediaController.PlaybackInfo i) {
        soon();
    }

    private void soon() {
        main.removeCallbacksAndMessages(this);
        main.postDelayed(this::send, this, 150);
    }

    private void send() {
        if (running != this || SyncService.context() == null)
            return;
        byte[] b;
        try {
            JSONArray l = new JSONArray();
            for (MediaController p : players.values()) {
                JSONObject o = describe(p);
                if (o != null)
                    l.put(o);
            }
            b = new JSONObject().put("do", "media.now").put("players", l).toString().getBytes(StandardCharsets.UTF_8);
        } catch (JSONException e) {
            throw new RuntimeException(e);
        }
        later.execute(() -> ShareActivity.request(b));
    }

    private JSONObject describe(MediaController p) throws JSONException {
        PlaybackState s = p.getPlaybackState();
        MediaMetadata m = p.getMetadata();
        int state = s == null ? PlaybackState.STATE_NONE : s.getState();
        boolean playing = state == PlaybackState.STATE_PLAYING || state == PlaybackState.STATE_BUFFERING;
        String title = text(m, MediaMetadata.METADATA_KEY_TITLE);
        if (!playing && title.isEmpty())
            return null; // nothing to play
        long can = s == null ? 0 : s.getActions();
        String name = p.getPackageName();
        try {
            PackageManager x = context.getPackageManager();
            name = x.getApplicationLabel(x.getApplicationInfo(name, 0)).toString();
        } catch (PackageManager.NameNotFoundException e) {
            // Its name is good enough.
        }
        MediaController.PlaybackInfo i = p.getPlaybackInfo();
        int most = i == null || i.getVolumeControl() == 0 ? 0 : i.getMaxVolume();
        long length = m == null ? 0 : Math.max(0, m.getLong(MediaMetadata.METADATA_KEY_DURATION)), at = 0;
        if (s != null) {
            at = s.getPosition(); // as it was at that time
            if (state == PlaybackState.STATE_PLAYING && s.getLastPositionUpdateTime() > 0)
                at += (long) ((SystemClock.elapsedRealtime() - s.getLastPositionUpdateTime()) * s.getPlaybackSpeed());
        }
        return new JSONObject().put("id", p.getPackageName()).put("name", name)
                .put("title", title).put("artist", text(m, MediaMetadata.METADATA_KEY_ARTIST)).put("album", text(m, MediaMetadata.METADATA_KEY_ALBUM))
                .put("playing", playing).put("art", art(m))
                .put("canNext", (can & PlaybackState.ACTION_SKIP_TO_NEXT) != 0).put("canPrevious", (can & PlaybackState.ACTION_SKIP_TO_PREVIOUS) != 0)
                .put("canSeek", (can & PlaybackState.ACTION_SEEK_TO) != 0).put("length", length / 1000).put("position", Math.max(0, Math.min(at, length)) / 1000)
                .put("volume", most <= 0 ? -1 : Math.round(100f * i.getCurrentVolume() / most));
    }

    private String art(MediaMetadata m) {
        if (m != null)
            for (String key : new String[] {MediaMetadata.METADATA_KEY_ALBUM_ART, MediaMetadata.METADATA_KEY_ART, MediaMetadata.METADATA_KEY_DISPLAY_ICON})
                if (m.getBitmap(key) != null)
                    return Thumb.of(context, m.getBitmap(key));
        return "";
    }

    private static String text(MediaMetadata m, String key) {
        CharSequence s = m == null ? null : m.getText(key);
        return s == null ? "" : s.toString();
    }

    /** Called by the core, by way of PhoneData. */
    static void act(String action, String id, int value) throws Exception {
        Media m = running;
        MediaController p = m == null ? null : m.players.get(id);
        if (p == null)
            throw new Exception("that player is gone");
        MediaController.TransportControls t = p.getTransportControls();
        switch (action) {
        case "play":
            PlaybackState s = p.getPlaybackState();
            if (s != null && (s.getState() == PlaybackState.STATE_PLAYING || s.getState() == PlaybackState.STATE_BUFFERING))
                t.pause();
            else
                t.play();
            break;
        case "next":
            t.skipToNext();
            break;
        case "previous":
            t.skipToPrevious();
            break;
        case "seek":
            t.seekTo(value * 1000L);
            break;
        case "volume":
            p.setVolumeTo(Math.round(value * p.getPlaybackInfo().getMaxVolume() / 100f), 0);
            break;
        }
    }
}
