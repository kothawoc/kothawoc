package io.github.kothawoc.app;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.PixelFormat;
import android.hardware.display.DisplayManager;
import android.media.AudioManager;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.Settings;
import android.util.DisplayMetrics;
import android.view.Display;
import android.view.Gravity;
import android.view.KeyCharacterMap;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowManager;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.inputmethod.EditorInfo;

import org.json.JSONException;
import org.json.JSONObject;

/**
 * Lets another device use this phone with its mouse and keyboard. Android runs this only if the user has allowed it in
 * the settings. Which device may do so, and when, is decided in app/remote.go.
 * Everything is measured in units that do not depend on how fine the screen is, as a mouse moves by them.
 */
public class Hands extends AccessibilityService {
    private static volatile Hands running;
    private static final Handler main = new Handler(Looper.getMainLooper());
    private static final int SEGMENT = 40; // ms of a finger that is still down
    private static final int POINTER = 26; // its size

    private Pointer pointer;
    private WindowManager.LayoutParams where;
    private float x = -1, y;

    // A finger on the screen goes on from one piece to the next, so that things follow the pointer.
    private boolean down, busy;
    private GestureDescription.StrokeDescription finger; // the last piece, if it goes on
    private float atX, atY;                              // where it ended
    private float scrollX, scrollY;
    private double zoom; // the logarithm of how much, still to do
    private int mods;                                    // of KeyEvent

    static boolean allowed(Context c) {
        String l = Settings.Secure.getString(c.getContentResolver(), Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES);
        return l != null && (l.contains(new ComponentName(c, Hands.class).flattenToString()) || l.contains(new ComponentName(c, Hands.class).flattenToShortString()));
    }

    @Override
    protected void onServiceConnected() {
        running = this;
    }

    @Override
    public boolean onUnbind(Intent i) {
        if (running == this)
            running = null;
        hide();
        return false;
    }

    @Override
    public void onAccessibilityEvent(AccessibilityEvent e) {}

    @Override
    public void onInterrupt() {}

    /** Opens something, which Android lets this do also when the app is not in front. */
    static boolean open(Intent i) {
        Hands h = running;
        if (h == null)
            return false;
        h.startActivity(i);
        return true;
    }

    /** Called by the core, by way of PhoneData. It returns at once, and keeps the order. */
    static void act(Context c, JSONObject r, JSONObject out) throws Exception {
        Hands h = running;
        if (h == null)
            throw new Exception("Android does not allow it yet. On the phone, open the menu next to this device and switch on \"Let it control this phone\" again.");
        double x = r.optDouble("x", 0), y = r.optDouble("y", 0);
        int value = r.optInt("value");
        switch (r.getString("action")) {
        case "size":
            DisplayMetrics m = h.metrics();
            out.put("w", m.widthPixels / m.density).put("h", m.heightPixels / m.density);
            break;
        case "move":
            main.post(() -> h.to(h.x + (float) x * h.density(), h.y + (float) y * h.density()));
            break;
        case "place":
            main.post(() -> h.to((float) x * h.density(), (float) y * h.density()));
            break;
        case "scroll":
            main.post(() -> h.scroll((float) x, (float) y));
            break;
        case "zoom":
            main.post(() -> h.zoom((float) y));
            break;
        case "press":
        case "release":
            boolean yes = r.getString("action").equals("press");
            main.post(() -> h.button(value, yes));
            break;
        case "key":
        case "code":
            String name = r.optString("key"), text = r.optString("text");
            boolean code = r.getString("action").equals("code");
            main.post(() -> {
                h.mods = value;
                if (code)
                    h.code(name);
                else
                    h.key(name, text);
            });
            break;
        case "end":
            main.post(h::end);
            break;
        }
    }

    // The pointer.

    private DisplayMetrics metrics() {
        DisplayMetrics m = new DisplayMetrics();
        getSystemService(DisplayManager.class).getDisplay(Display.DEFAULT_DISPLAY).getRealMetrics(m);
        return m;
    }

    private float density() {
        return metrics().density;
    }

    private void to(float nx, float ny) {
        DisplayMetrics m = metrics();
        if (x < 0) { // the first time, from the middle
            nx += m.widthPixels / 2f + 1;
            ny += m.heightPixels / 2f;
        }
        x = Math.max(0, Math.min(m.widthPixels - 1, nx));
        y = Math.max(0, Math.min(m.heightPixels - 1, ny));
        show(m);
        step();
    }

    private void show(DisplayMetrics m) {
        if (running != this)
            return; // Android has ended it, and allows no pointer any more
        main.removeCallbacks(hide);
        main.postDelayed(hide, 5000);
        WindowManager w = getSystemService(WindowManager.class);
        if (pointer == null) {
            int size = Math.round(POINTER * m.density);
            pointer = new Pointer(this);
            where = new WindowManager.LayoutParams(size, size, WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY,
                    WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE | WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE
                            | WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS | WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN,
                    PixelFormat.TRANSLUCENT);
            where.gravity = Gravity.TOP | Gravity.LEFT;
            if (Build.VERSION.SDK_INT >= 30)
                where.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS;
            else if (Build.VERSION.SDK_INT >= 28)
                where.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
            if (Build.VERSION.SDK_INT >= 30)
                where.setFitInsetsTypes(0);
            where.x = Math.round(x);
            where.y = Math.round(y);
            w.addView(pointer, where);
            return;
        }
        where.x = Math.round(x);
        where.y = Math.round(y);
        w.updateViewLayout(pointer, where);
    }

    private final Runnable hide = this::hide;

    private void hide() {
        main.removeCallbacks(hide);
        if (pointer != null)
            getSystemService(WindowManager.class).removeView(pointer);
        pointer = null;
    }

    private static class Pointer extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path arrow = new Path();

        Pointer(Context c) {
            super(c);
            float s = POINTER * c.getResources().getDisplayMetrics().density / 24;
            float[] p = {1, 1, 1, 18, 5.2f, 14.4f, 8, 21, 11, 19.8f, 8.2f, 13.4f, 14, 13.4f};
            arrow.moveTo(p[0] * s, p[1] * s);
            for (int i = 2; i < p.length; i += 2)
                arrow.lineTo(p[i] * s, p[i + 1] * s);
            arrow.close();
            paint.setStrokeWidth(1.4f * s);
        }

        @Override
        protected void onDraw(Canvas c) {
            paint.setColor(Color.BLACK);
            paint.setStyle(Paint.Style.FILL);
            c.drawPath(arrow, paint);
            paint.setColor(Color.WHITE);
            paint.setStyle(Paint.Style.STROKE);
            c.drawPath(arrow, paint);
        }
    }

    // The finger.

    /** 0 is the left button: a finger. The others do what a phone has no finger for. */
    private void button(int b, boolean yes) {
        if (b != 0) {
            if (yes)
                performGlobalAction(b == 1 ? GLOBAL_ACTION_HOME : b == 4 ? GLOBAL_ACTION_RECENTS : GLOBAL_ACTION_BACK);
            return;
        }
        if (x < 0)
            to(0, 0);
        down = yes;
        if (yes && finger == null) {
            atX = Math.max(1, Math.round(x));
            atY = Math.round(y);
            clicked = true;
        }
        step();
    }

    private boolean clicked; // the button was pressed, and that has not been passed on

    private void step() {
        if (busy)
            return;
        boolean first = finger == null;
        if (first && !clicked)
            return;
        clicked = false;
        Path p = new Path();
        p.moveTo(atX, atY); // at first where it was pressed, even if the pointer has gone on
        if (!first) {
            atX = Math.round(x);
            atY = Math.round(y);
        }
        nudge = !nudge;
        if (first || atX == lastX && atY == lastY) // Android does not go on from a finger that is quite still
            atX += nudge || atX < 1 ? 1 : -1;
        p.lineTo(atX, atY);
        lastX = atX;
        lastY = atY;
        send(first ? new GestureDescription.StrokeDescription(p, 0, SEGMENT, down) : finger.continueStroke(p, 0, SEGMENT, down));
    }

    private float lastX, lastY;
    private boolean nudge;

    private void send(GestureDescription.StrokeDescription... strokes) {
        GestureDescription.StrokeDescription s = strokes[0];
        boolean goesOn = s.willContinue();
        GestureDescription.Builder all = new GestureDescription.Builder();
        for (GestureDescription.StrokeDescription x : strokes)
            all.addStroke(x);
        busy = dispatchGesture(all.build(), new GestureResultCallback() {
            @Override
            public void onCompleted(GestureDescription g) {
                busy = false;
                finger = goesOn ? s : null;
                next();
            }

            @Override
            public void onCancelled(GestureDescription g) { // somebody has touched the screen
                busy = false;
                finger = null;
                scrollX = scrollY = 0;
                zoom = 0;
                next();
            }
        }, main);
        if (!busy)
            finger = null;
    }

    private void next() {
        step();
        if (!busy)
            swipe();
        if (!busy)
            pinch();
    }

    private void zoom(float dy) {
        zoom -= dy / 15 * Math.log(1.2); // a turn of the wheel is 15
        pinch();
    }

    /** Zooming is two fingers that go apart or together, above and below the pointer, or beside it on a wide screen. */
    private void pinch() {
        if (busy || down || Math.abs(zoom) < 0.05)
            return;
        if (x < 0)
            to(0, 0);
        DisplayMetrics m = metrics();
        boolean across = m.widthPixels > m.heightPixels;
        float size = across ? m.widthPixels : m.heightPixels, edge = 60 * m.density;
        // Android only takes fingers that are 27 mm apart for zooming, and begins after a small way.
        float near = 15 * m.xdpi / 25.4f, slop = 8 * m.density, most = size / 2 - edge;
        near = Math.min(Math.max(near, 90 * m.density), most / 2);
        double now = Math.min(Math.abs(zoom), Math.log((most - slop) / near));
        float far = (float) (near * Math.exp(now)) + slop;
        boolean in = zoom > 0;
        zoom = in ? zoom - now : zoom + now;
        float middle = Math.max(edge + far, Math.min(size - edge - far, across ? x : y));
        GestureDescription.StrokeDescription[] l = new GestureDescription.StrokeDescription[2];
        for (int i = 0; i < 2; i++) {
            float a = middle + (i == 0 ? -1 : 1) * (in ? near : far), b = middle + (i == 0 ? -1 : 1) * (in ? far : near);
            Path p = new Path();
            p.moveTo(across ? a : x, across ? y : a);
            p.lineTo(across ? b : x, across ? y : b);
            l[i] = new GestureDescription.StrokeDescription(p, 0, 160, false);
        }
        send(l);
    }

    private void scroll(float dx, float dy) {
        float f = 4 * density(); // a turn of the wheel is 15
        scrollX += dx * f;
        scrollY += dy * f;
        swipe();
    }

    /** Scrolling is a finger that moves the other way. */
    private void swipe() {
        float least = 24 * density(); // less may be taken for a tap
        if (busy || down || Math.max(Math.abs(scrollX), Math.abs(scrollY)) < least)
            return;
        if (x < 0)
            to(0, 0);
        DisplayMetrics m = metrics();
        boolean across = Math.abs(scrollX) > Math.abs(scrollY);
        float size = across ? m.widthPixels : m.heightPixels, edge = 60 * m.density; // where Android has gestures of its own
        float way = Math.max(-size / 2, Math.min(size / 2, across ? scrollX : scrollY));
        scrollX = across ? scrollX - way : 0;
        scrollY = across ? 0 : scrollY - way;
        float from = Math.max(edge, Math.min(size - edge, across ? x : y)), to = from - way;
        if (to < edge) {
            from += edge - to;
            to = edge;
        } else if (to > size - edge) {
            from -= to - (size - edge);
            to = size - edge;
        }
        Path p = new Path();
        p.moveTo(across ? from : x, across ? y : from);
        p.lineTo(across ? to : x, across ? y : to);
        send(new GestureDescription.StrokeDescription(p, 0, 120, false));
    }

    private void end() {
        mods = 0;
        scrollX = scrollY = 0;
        zoom = 0;
        if (down)
            button(0, false);
        hide();
    }

    // The keyboard.

    private void key(String name, String text) {
        AudioManager a = getSystemService(AudioManager.class);
        switch (name) {
        case "escape":
            performGlobalAction(GLOBAL_ACTION_BACK);
            return;
        case "super":
            performGlobalAction(GLOBAL_ACTION_HOME);
            return;
        case "louder":
            a.adjustSuggestedStreamVolume(AudioManager.ADJUST_RAISE, AudioManager.STREAM_MUSIC, AudioManager.FLAG_SHOW_UI);
            return;
        case "quieter":
            a.adjustSuggestedStreamVolume(AudioManager.ADJUST_LOWER, AudioManager.STREAM_MUSIC, AudioManager.FLAG_SHOW_UI);
            return;
        case "mute":
            a.adjustSuggestedStreamVolume(AudioManager.ADJUST_TOGGLE_MUTE, AudioManager.STREAM_MUSIC, AudioManager.FLAG_SHOW_UI);
            return;
        case "play":
            media(a, KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE);
            return;
        case "next":
            media(a, KeyEvent.KEYCODE_MEDIA_NEXT);
            return;
        case "previous":
            media(a, KeyEvent.KEYCODE_MEDIA_PREVIOUS);
            return;
        }
        if (!text.isEmpty()) {
            if ((mods & (KeyEvent.META_CTRL_ON | KeyEvent.META_ALT_ON)) == 0) {
                Typing.text(this, text);
                return;
            }
            KeyEvent[] l = KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD).getEvents(text.toLowerCase(java.util.Locale.ROOT).toCharArray());
            if (l != null && l.length > 0)
                Typing.press(this, l[0].getKeyCode(), mods);
            return;
        }
        int k = KeyEvent.keyCodeFromString("KEYCODE_" + name);
        if (k != KeyEvent.KEYCODE_UNKNOWN)
            Typing.press(this, k, mods);
    }

    private static void media(AudioManager a, int k) {
        a.dispatchMediaKeyEvent(new KeyEvent(KeyEvent.ACTION_DOWN, k));
        a.dispatchMediaKeyEvent(new KeyEvent(KeyEvent.ACTION_UP, k));
    }

    /** A key by its place, for which Android has its own keyboard, that of the United States. */
    private void code(String name) {
        int k = KeyEvent.keyCodeFromString("KEYCODE_" + name);
        int c = k == KeyEvent.KEYCODE_UNKNOWN ? 0 : KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD).get(k, mods & (KeyEvent.META_SHIFT_MASK | KeyEvent.META_CAPS_LOCK_ON) | KeyEvent.META_NUM_LOCK_ON);
        if (c > 31 && (c & KeyCharacterMap.COMBINING_ACCENT) == 0)
            key("", new String(Character.toChars(c)));
        else
            key(name, "");
    }

    /** Typing goes to the field that has the cursor. */
    private static class Typing {
        static void text(Hands h, String s) {
            if (Build.VERSION.SDK_INT >= 33)
                New.text(h, s);
            else
                change(h, s, 0);
        }

        static void press(Hands h, int k, int mods) {
            if (Build.VERSION.SDK_INT >= 33 && New.press(h, k, mods))
                return;
            switch (k) {
            case KeyEvent.KEYCODE_DEL:
                change(h, "", -1);
                return;
            case KeyEvent.KEYCODE_FORWARD_DEL:
                change(h, "", 1);
                return;
            case KeyEvent.KEYCODE_ENTER:
                AccessibilityNodeInfo n = h.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
                if (n != null && n.isEditable()) {
                    if (n.isMultiLine() || Build.VERSION.SDK_INT < 30 || !n.performAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_IME_ENTER.getId()))
                        change(h, "\n", 0);
                    return;
                }
            }
            if (Build.VERSION.SDK_INT < 33) {
                edit(h, k, mods);
                return;
            }
            int a = k == KeyEvent.KEYCODE_DPAD_UP ? GLOBAL_ACTION_DPAD_UP : k == KeyEvent.KEYCODE_DPAD_DOWN ? GLOBAL_ACTION_DPAD_DOWN
                    : k == KeyEvent.KEYCODE_DPAD_LEFT ? GLOBAL_ACTION_DPAD_LEFT : k == KeyEvent.KEYCODE_DPAD_RIGHT ? GLOBAL_ACTION_DPAD_RIGHT
                    : k == KeyEvent.KEYCODE_ENTER ? GLOBAL_ACTION_DPAD_CENTER : 0;
            if (a != 0)
                h.performGlobalAction(a);
        }

        /** What keys do in a field, for older versions: move the cursor, select, and use the clipboard. */
        private static void edit(Hands h, int k, int mods) {
            AccessibilityNodeInfo n = h.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
            if (n == null)
                return;
            boolean shift = (mods & KeyEvent.META_SHIFT_ON) != 0, ctrl = (mods & KeyEvent.META_CTRL_ON) != 0;
            if (k == KeyEvent.KEYCODE_TAB) {
                AccessibilityNodeInfo next = n.focusSearch(shift ? View.FOCUS_BACKWARD : View.FOCUS_FORWARD);
                if (next != null)
                    next.performAction(AccessibilityNodeInfo.ACTION_FOCUS);
                return;
            }
            if (!n.isEditable())
                return;
            if (ctrl && k == KeyEvent.KEYCODE_V) {
                n.performAction(AccessibilityNodeInfo.ACTION_PASTE);
                return;
            }
            if (n.isPassword())
                return;
            if (ctrl && (k == KeyEvent.KEYCODE_C || k == KeyEvent.KEYCODE_X)) {
                n.performAction(k == KeyEvent.KEYCODE_C ? AccessibilityNodeInfo.ACTION_COPY : AccessibilityNodeInfo.ACTION_CUT);
                return;
            }
            String t = n.isShowingHintText() || n.getText() == null ? "" : n.getText().toString();
            int from = n.getTextSelectionStart(), at = n.getTextSelectionEnd();
            if (from < 0 || at < 0 || from > t.length() || at > t.length())
                from = at = t.length();
            if (backwards && from < at && from == low && at == high) {
                from = high;
                at = low;
            }
            int line = t.lastIndexOf('\n', at - 1) + 1, end = t.indexOf('\n', at); // where it is
            if (end < 0)
                end = t.length();
            switch (k) {
            case KeyEvent.KEYCODE_A:
                if (!ctrl)
                    return;
                from = 0;
                at = t.length();
                shift = true;
                break;
            case KeyEvent.KEYCODE_DPAD_LEFT:
                if (from != at && !shift)
                    at = Math.min(from, at);
                else
                    do {
                        at = at > 0 ? Character.offsetByCodePoints(t, at, -1) : 0;
                    } while (ctrl && at > 0 && !(word(t, at) && !word(t, at - 1)));
                break;
            case KeyEvent.KEYCODE_DPAD_RIGHT:
                if (from != at && !shift)
                    at = Math.max(from, at);
                else
                    do {
                        at = at < t.length() ? Character.offsetByCodePoints(t, at, 1) : at;
                    } while (ctrl && at < t.length() && !(word(t, at - 1) && !word(t, at)));
                break;
            case KeyEvent.KEYCODE_MOVE_HOME:
                at = ctrl ? 0 : line;
                break;
            case KeyEvent.KEYCODE_MOVE_END:
                at = ctrl ? t.length() : end;
                break;
            case KeyEvent.KEYCODE_DPAD_UP: // by whole lines, as it is not known where they are wrapped
                at = line == 0 ? 0 : Math.min(line - 1, t.lastIndexOf('\n', line - 2) + 1 + at - line);
                break;
            case KeyEvent.KEYCODE_DPAD_DOWN:
                int after = end < t.length() ? t.indexOf('\n', end + 1) : t.length();
                at = end == t.length() ? end : Math.min(after < 0 ? t.length() : after, end + 1 + at - line);
                break;
            default:
                return;
            }
            select(n, shift ? from : at, at);
        }

        private static boolean word(String t, int i) {
            return Character.isLetterOrDigit(t.charAt(i));
        }

        // The last selection. Android takes it only with the smaller end first, so it does not say which one moves.
        private static int low, high;
        private static boolean backwards;

        private static void select(AccessibilityNodeInfo n, int anchor, int at) {
            int from = Math.min(anchor, at), to = Math.max(anchor, at);
            low = from;
            high = to;
            backwards = at < anchor;
            Bundle b = new Bundle();
            b.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, from);
            b.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, to);
            n.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, b);
        }

        /** The way of older versions: the whole text of the field is written again. */
        private static void change(Hands h, String s, int delete) {
            AccessibilityNodeInfo n = h.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
            // The text of a password is not given, so the rest of it would be lost.
            if (n == null || !n.isEditable() || n.isPassword())
                return;
            CharSequence t = n.isShowingHintText() || n.getText() == null ? "" : n.getText();
            int from = n.getTextSelectionStart(), to = n.getTextSelectionEnd();
            if (from < 0 || to < 0 || from > t.length() || to > t.length())
                from = to = t.length();
            if (from > to) {
                int x = from;
                from = to;
                to = x;
            }
            if (from == to && delete < 0 && from > 0)
                from = Character.offsetByCodePoints(t, from, -1);
            if (from == to && delete > 0 && to < t.length())
                to = Character.offsetByCodePoints(t, to, 1);
            Bundle b = new Bundle();
            b.putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, t.subSequence(0, from) + s + t.subSequence(to, t.length()));
            n.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, b);
            select(n, from + s.length(), from + s.length());
        }
    }

    /** Since Android 13 a service can type as a keyboard does. */
    @android.annotation.TargetApi(33)
    private static class New {
        private static android.accessibilityservice.InputMethod.AccessibilityInputConnection field(Hands h) {
            android.accessibilityservice.InputMethod m = h.getInputMethod();
            return m == null || !m.getCurrentInputStarted() ? null : m.getCurrentInputConnection();
        }

        static void text(Hands h, String s) {
            android.accessibilityservice.InputMethod.AccessibilityInputConnection c = field(h);
            if (c != null)
                c.commitText(s, 1, null);
        }

        static boolean press(Hands h, int k, int mods) {
            android.accessibilityservice.InputMethod.AccessibilityInputConnection c = field(h);
            if (c == null)
                return false;
            EditorInfo i = h.getInputMethod().getCurrentInputEditorInfo();
            if (k == KeyEvent.KEYCODE_ENTER && i != null) {
                int a = i.imeOptions & EditorInfo.IME_MASK_ACTION;
                if ((i.imeOptions & EditorInfo.IME_FLAG_NO_ENTER_ACTION) == 0 && a != EditorInfo.IME_ACTION_NONE && a != EditorInfo.IME_ACTION_UNSPECIFIED) {
                    c.performEditorAction(a); // such as to search
                    return true;
                }
            }
            long now = SystemClock.uptimeMillis();
            c.sendKeyEvent(new KeyEvent(now, now, KeyEvent.ACTION_DOWN, k, 0, mods));
            c.sendKeyEvent(new KeyEvent(now, now, KeyEvent.ACTION_UP, k, 0, mods));
            return true;
        }
    }
}
