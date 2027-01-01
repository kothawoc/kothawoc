package io.github.kothawoc.app;

import android.database.Cursor;
import android.database.MatrixCursor;
import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import android.provider.DocumentsContract.Root;
import android.provider.DocumentsProvider;
import android.webkit.MimeTypeMap;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.util.Locale;

/**
 * Shows the synced folder in the Files app and in the file pickers of all apps.
 * The files themselves are in the app's private storage, which needs no
 * permission and which other apps cannot read. An app gets only what the user
 * picks for it.
 */
public class SyncedFiles extends DocumentsProvider {
    static final String AUTHORITY = "io.github.kothawoc.app.files";
    static final String ROOT = "self";
    private static final String[] ROOTS = {Root.COLUMN_ROOT_ID, Root.COLUMN_FLAGS, Root.COLUMN_ICON, Root.COLUMN_TITLE,
            Root.COLUMN_SUMMARY, Root.COLUMN_DOCUMENT_ID, Root.COLUMN_AVAILABLE_BYTES};
    private static final String[] DOCUMENTS = {Document.COLUMN_DOCUMENT_ID, Document.COLUMN_MIME_TYPE, Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_LAST_MODIFIED, Document.COLUMN_FLAGS, Document.COLUMN_SIZE};

    private File base;

    @Override
    public boolean onCreate() {
        // The same as in SyncService. The core makes the folder.
        base = new File(getContext().getFilesDir(), "profile/self");
        return true;
    }

    // An id is the path in the synced folder, starting with "/".
    private File file(String id) throws FileNotFoundException {
        try {
            File f = new File(base, id).getCanonicalFile();
            String root = base.getCanonicalPath();
            if (!f.getPath().equals(root) && !f.getPath().startsWith(root + "/"))
                throw new FileNotFoundException(id);
            if (hidden(id(f)) || !f.exists())
                throw new FileNotFoundException(id);
            return f;
        } catch (IOException e) {
            throw new FileNotFoundException(id);
        }
    }

    private String id(File f) throws IOException {
        String p = f.getCanonicalPath().substring(base.getCanonicalPath().length());
        return p.isEmpty() ? "/" : p;
    }

    /** The core's own folder. */
    private static boolean hidden(String id) {
        String s = id.toLowerCase(Locale.ROOT);
        return s.equals("/.sync") || s.startsWith("/.sync/");
    }

    private void add(MatrixCursor c, File f) throws FileNotFoundException {
        String id;
        try {
            id = id(f);
        } catch (IOException e) {
            throw new FileNotFoundException(f.getName());
        }
        if (hidden(id))
            return;
        boolean top = id.equals("/");
        int flags = f.isDirectory() ? Document.FLAG_DIR_SUPPORTS_CREATE : Document.FLAG_SUPPORTS_WRITE;
        if (!top)
            flags |= Document.FLAG_SUPPORTS_DELETE | Document.FLAG_SUPPORTS_RENAME;
        c.newRow().add(Document.COLUMN_DOCUMENT_ID, id)
                .add(Document.COLUMN_MIME_TYPE, type(f))
                .add(Document.COLUMN_DISPLAY_NAME, top ? getContext().getString(R.string.files) : f.getName())
                .add(Document.COLUMN_LAST_MODIFIED, f.lastModified())
                .add(Document.COLUMN_FLAGS, flags)
                .add(Document.COLUMN_SIZE, f.isDirectory() ? null : f.length());
    }

    private static String type(File f) {
        if (f.isDirectory())
            return Document.MIME_TYPE_DIR;
        String n = f.getName();
        String t = MimeTypeMap.getSingleton().getMimeTypeFromExtension(n.substring(n.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT));
        return t == null ? "application/octet-stream" : t;
    }

    private void changed(String parent) {
        getContext().getContentResolver().notifyChange(DocumentsContract.buildChildDocumentsUri(AUTHORITY, parent), null);
    }

    private static String parent(String id) {
        int i = id.lastIndexOf('/');
        return i <= 0 ? "/" : id.substring(0, i);
    }

    @Override
    public Cursor queryRoots(String[] columns) {
        MatrixCursor c = new MatrixCursor(columns != null ? columns : ROOTS);
        if (base.isDirectory())
            c.newRow().add(Root.COLUMN_ROOT_ID, ROOT)
                    .add(Root.COLUMN_FLAGS, Root.FLAG_SUPPORTS_CREATE | Root.FLAG_SUPPORTS_IS_CHILD | Root.FLAG_LOCAL_ONLY)
                    .add(Root.COLUMN_ICON, R.drawable.icon)
                    .add(Root.COLUMN_TITLE, getContext().getString(R.string.app_name))
                    .add(Root.COLUMN_SUMMARY, getContext().getString(R.string.files))
                    .add(Root.COLUMN_DOCUMENT_ID, "/")
                    .add(Root.COLUMN_AVAILABLE_BYTES, base.getUsableSpace());
        return c;
    }

    @Override
    public Cursor queryDocument(String id, String[] columns) throws FileNotFoundException {
        MatrixCursor c = new MatrixCursor(columns != null ? columns : DOCUMENTS);
        add(c, file(id));
        return c;
    }

    @Override
    public Cursor queryChildDocuments(String id, String[] columns, String order) throws FileNotFoundException {
        MatrixCursor c = new MatrixCursor(columns != null ? columns : DOCUMENTS);
        File[] list = file(id).listFiles();
        if (list != null)
            for (File f : list)
                add(c, f);
        c.setNotificationUri(getContext().getContentResolver(), DocumentsContract.buildChildDocumentsUri(AUTHORITY, id));
        return c;
    }

    @Override
    public boolean isChildDocument(String parent, String id) {
        try { // not by the text alone, as an app may ask for "/given/../other"
            return new File(base, id).getCanonicalPath().startsWith(new File(base, parent).getCanonicalPath() + "/");
        } catch (IOException e) {
            return false;
        }
    }

    @Override
    public ParcelFileDescriptor openDocument(String id, String mode, CancellationSignal s) throws FileNotFoundException {
        return ParcelFileDescriptor.open(file(id), ParcelFileDescriptor.parseMode(mode));
    }

    @Override
    public String getDocumentType(String id) throws FileNotFoundException {
        return type(file(id));
    }

    // Finds a name that is free: "a.txt", "a (1).txt" and so on.
    private File free(File dir, String name) throws FileNotFoundException {
        if (name.contains("/") || name.isEmpty() || name.equals(".") || name.equals("..") || hidden("/" + name))
            throw new FileNotFoundException("this name cannot be used: " + name);
        int dot = name.lastIndexOf('.');
        String start = dot > 0 ? name.substring(0, dot) : name, end = dot > 0 ? name.substring(dot) : "";
        File f = new File(dir, name);
        for (int i = 1; f.exists(); i++)
            f = new File(dir, start + " (" + i + ")" + end);
        return f;
    }

    @Override
    public synchronized String createDocument(String parent, String type, String name) throws FileNotFoundException {
        try {
            File f = free(file(parent), name);
            if (!(type.equals(Document.MIME_TYPE_DIR) ? f.mkdir() : f.createNewFile()))
                throw new FileNotFoundException("cannot create " + name);
            changed(parent);
            return id(f);
        } catch (IOException e) {
            throw new FileNotFoundException(e.getMessage());
        }
    }

    @Override
    public synchronized String renameDocument(String id, String name) throws FileNotFoundException {
        File from = file(id);
        if (from.equals(file("/")))
            throw new FileNotFoundException(id);
        File to = free(from.getParentFile(), name);
        if (!from.renameTo(to))
            throw new FileNotFoundException("cannot rename " + id);
        changed(parent(id));
        try {
            return id(to);
        } catch (IOException e) {
            throw new FileNotFoundException(name);
        }
    }

    @Override
    public synchronized void deleteDocument(String id) throws FileNotFoundException {
        File f = file(id);
        if (f.equals(file("/")) || !delete(f))
            throw new FileNotFoundException("cannot delete " + id);
        changed(parent(id));
    }

    private static boolean delete(File f) {
        File[] list = f.listFiles();
        if (list != null)
            for (File g : list)
                if (!delete(g))
                    return false;
        return f.delete();
    }
}
