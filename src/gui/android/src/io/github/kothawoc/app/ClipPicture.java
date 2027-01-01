package io.github.kothawoc.app;

import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.graphics.Bitmap;
import android.graphics.ImageDecoder;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.nio.file.Files;

/**
 * A picture on the clipboard. Android keeps only its address there, so it is served from here. Other apps can read
 * it only once the user pastes it.
 */
public class ClipPicture extends ContentProvider {
    private static final int MOST = 50_000_000; // pixels

    private static File file(Context c) {
        return new File(c.getCacheDir(), "clipboard.png");
    }

    static void set(Context c, byte[] png) throws IOException {
        File next = new File(c.getCacheDir(), "clipboard.new");
        Files.write(next.toPath(), png);
        if (!next.renameTo(file(c)))
            throw new IOException("cannot keep the picture");
        // Another address each time, as apps remember what they have loaded.
        Uri u = Uri.parse("content://io.github.kothawoc.app.clip/" + System.currentTimeMillis() + ".png");
        new Handler(Looper.getMainLooper()).post(() ->
                c.getSystemService(ClipboardManager.class).setPrimaryClip(new ClipData("", new String[] {"image/png"}, new ClipData.Item(u))));
    }

    /** Returns a picture that another app has copied, as a PNG file, or null if it is none. */
    static byte[] get(Context c, Uri u) throws IOException {
        String type = u == null || !"content".equals(u.getScheme()) ? null : c.getContentResolver().getType(u);
        if (type == null || !type.startsWith("image/"))
            return null;
        Bitmap b = ImageDecoder.decodeBitmap(ImageDecoder.createSource(c.getContentResolver(), u), (d, info, s) -> {
            if ((long) info.getSize().getWidth() * info.getSize().getHeight() > MOST)
                throw new IllegalArgumentException(c.getString(R.string.clip_large));
            d.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE);
        });
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        b.compress(Bitmap.CompressFormat.PNG, 100, out);
        return out.toByteArray();
    }

    @Override
    public ParcelFileDescriptor openFile(Uri u, String mode) throws FileNotFoundException {
        if (!mode.equals("r"))
            throw new FileNotFoundException("only for reading");
        return ParcelFileDescriptor.open(file(getContext()), ParcelFileDescriptor.MODE_READ_ONLY);
    }

    @Override
    public String getType(Uri u) {
        return "image/png";
    }

    @Override
    public Cursor query(Uri u, String[] columns, String where, String[] args, String order) {
        MatrixCursor c = new MatrixCursor(new String[] {OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE});
        c.addRow(new Object[] {u.getLastPathSegment(), file(getContext()).length()});
        return c;
    }

    @Override
    public boolean onCreate() {
        return true;
    }

    @Override
    public Uri insert(Uri u, ContentValues v) {
        return null;
    }

    @Override
    public int delete(Uri u, String where, String[] args) {
        return 0;
    }

    @Override
    public int update(Uri u, ContentValues v, String where, String[] args) {
        return 0;
    }
}
