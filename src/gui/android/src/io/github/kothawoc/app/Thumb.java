package io.github.kothawoc.app;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.drawable.BitmapDrawable;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.Icon;
import android.util.Base64;

import java.io.ByteArrayOutputStream;

/** Small pictures for app/thumb.go. */
class Thumb {
    private static final int SIDE = 400;

    static String of(Context c, Bitmap b) {
        return of(c, b, SIDE);
    }

    static String of(Context c, Bitmap b, int side) {
        return b == null ? "" : of(new BitmapDrawable(c.getResources(), b), b.getWidth(), b.getHeight(), side);
    }

    /** An app may give anything as its picture, so what cannot be used is left out. */
    static String of(Context c, Icon i) {
        try {
            Drawable d = i == null ? null : i.loadDrawable(c);
            return d == null ? "" : of(d, d.getIntrinsicWidth(), d.getIntrinsicHeight(), SIDE);
        } catch (RuntimeException e) {
            return "";
        }
    }

    private static String of(Drawable d, int w, int h, int side) {
        if (w < 1 || h < 1)
            return "";
        float by = Math.min(1, (float) side / Math.max(w, h));
        w = Math.max(1, Math.round(w * by));
        h = Math.max(1, Math.round(h * by));
        try {
            Bitmap b = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888);
            Canvas c = new Canvas(b);
            c.drawColor(Color.WHITE);
            d.setBounds(0, 0, w, h);
            d.setFilterBitmap(true);
            d.draw(c);
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            b.compress(Bitmap.CompressFormat.JPEG, 90, out);
            return Base64.encodeToString(out.toByteArray(), Base64.NO_WRAP);
        } catch (RuntimeException e) {
            android.util.Log.i("kothawoc", "picture", e);
            return "";
        }
    }
}
