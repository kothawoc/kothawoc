package personalsync.app;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.graphics.ImageFormat;
import android.hardware.camera2.CameraAccessException;
import android.hardware.camera2.CameraCaptureSession;
import android.hardware.camera2.CameraCharacteristics;
import android.hardware.camera2.CameraDevice;
import android.hardware.camera2.CameraManager;
import android.hardware.camera2.CaptureRequest;
import android.hardware.camera2.params.StreamConfigurationMap;
import android.media.Image;
import android.media.ImageReader;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.Looper;
import android.util.Log;
import android.util.Size;
import android.view.OrientationEventListener;

import java.nio.ByteBuffer;
import java.util.Collections;

/** The camera, while the user gives it to a computer. The core says when, see app/camera.go. */
class Camera {
    private static final int WIDEST = 1280, HIGHEST = 720;
    private static final Handler main = new Handler(Looper.getMainLooper());

    private static String state = "off"; // or "opening", "on", "refused"
    private static boolean back; // the one on that side
    private static int round; // callbacks of an earlier one do not count
    private static HandlerThread thread;
    private static CameraDevice device;
    private static ImageReader reader;
    private static OrientationEventListener held;
    private static volatile int turned; // how the phone is held, in degrees

    // In gui/core/camera_android.c.
    private static native void frame(ByteBuffer y, ByteBuffer u, ByteBuffer v, int rowY, int rowC, int stepC, int w, int h, int turn);

    /** Called by the core, by way of PhoneData. */
    static synchronized String act(Context c, String action) {
        switch (action) {
        case "can":
            return c.getPackageManager().hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY) ? "yes" : "no";
        case "open":
            close();
            if (c.checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED)
                return state = "refused";
            state = "opening";
            int mine = round;
            main.post(() -> begin(c, mine));
            break;
        case "turn":
            if (!state.equals("on"))
                break;
            back = !back;
            shut();
            int next = round;
            main.post(() -> begin(c, next));
            break;
        case "stop":
            close();
            break;
        }
        return state;
    }

    private static synchronized void begin(Context c, int mine) {
        if (mine != round)
            return;
        try {
            SyncService.filming(true); // Android wants that first
            CameraManager m = c.getSystemService(CameraManager.class);
            String id = choose(m);
            CameraCharacteristics about = m.getCameraCharacteristics(id);
            Size size = size(about);
            Integer sensor = about.get(CameraCharacteristics.SENSOR_ORIENTATION);
            Integer side = about.get(CameraCharacteristics.LENS_FACING);
            int fixed = sensor == null ? 0 : sensor;
            int way = side != null && side == CameraCharacteristics.LENS_FACING_FRONT ? -1 : 1;
            thread = new HandlerThread("camera");
            thread.start();
            Handler on = new Handler(thread.getLooper());
            held = new OrientationEventListener(c) {
                @Override
                public void onOrientationChanged(int degrees) {
                    // Not at once when it is held askew. -1 is lying flat.
                    int off = Math.abs(degrees - turned);
                    if (degrees >= 0 && Math.min(off, 360 - off) > 55)
                        turned = (degrees + 45) / 90 * 90 % 360;
                }
            };
            held.enable();
            ImageReader r = ImageReader.newInstance(size.getWidth(), size.getHeight(), ImageFormat.YUV_420_888, 3);
            reader = r;
            r.setOnImageAvailableListener(x -> {
                try (Image i = x.acquireLatestImage()) {
                    if (i == null)
                        return;
                    Image.Plane[] p = i.getPlanes();
                    frame(p[0].getBuffer(), p[1].getBuffer(), p[2].getBuffer(), p[0].getRowStride(), p[1].getRowStride(), p[1].getPixelStride(),
                            i.getWidth(), i.getHeight(), (fixed + way * turned + 360) % 360);
                } catch (IllegalStateException e) {
                    Log.i("personalsync", "a picture was lost", e); // it is being closed
                }
            }, on);
            m.openCamera(id, new CameraDevice.StateCallback() {
                @Override
                public void onOpened(CameraDevice d) {
                    synchronized (Camera.class) {
                        if (mine != round) {
                            d.close();
                            return;
                        }
                        device = d;
                        film(d, r, on, mine);
                    }
                }

                @Override
                public void onDisconnected(CameraDevice d) { // another app has it now
                    d.close();
                    ended(mine, "off");
                }

                @Override
                public void onError(CameraDevice d, int error) {
                    Log.w("personalsync", "camera error " + error);
                    d.close();
                    ended(mine, "refused");
                }
            }, on);
        } catch (CameraAccessException | RuntimeException e) {
            Log.w("personalsync", "no camera", e);
            ended(mine, "refused");
        }
    }

    private static void film(CameraDevice d, ImageReader r, Handler on, int mine) {
        try {
            d.createCaptureSession(Collections.singletonList(r.getSurface()), new CameraCaptureSession.StateCallback() {
                @Override
                public void onConfigured(CameraCaptureSession s) {
                    synchronized (Camera.class) {
                        if (mine != round)
                            return;
                        try {
                            CaptureRequest.Builder b = d.createCaptureRequest(CameraDevice.TEMPLATE_RECORD);
                            b.addTarget(r.getSurface());
                            s.setRepeatingRequest(b.build(), null, on);
                            state = "on";
                        } catch (CameraAccessException | RuntimeException e) {
                            Log.w("personalsync", "no camera", e);
                            ended(mine, "refused");
                        }
                    }
                }

                @Override
                public void onConfigureFailed(CameraCaptureSession s) {
                    ended(mine, "refused");
                }
            }, on);
        } catch (CameraAccessException | RuntimeException e) {
            Log.w("personalsync", "no camera", e);
            ended(mine, "refused");
        }
    }

    /** The one on the side that is wanted, or any. */
    private static String choose(CameraManager m) throws CameraAccessException {
        int want = back ? CameraCharacteristics.LENS_FACING_BACK : CameraCharacteristics.LENS_FACING_FRONT;
        String[] all = m.getCameraIdList();
        for (String id : all) {
            Integer side = m.getCameraCharacteristics(id).get(CameraCharacteristics.LENS_FACING);
            if (side != null && side == want)
                return id;
        }
        if (all.length == 0)
            throw new IllegalStateException("no camera");
        return all[0];
    }

    /** The largest that is not larger than wanted. */
    private static Size size(CameraCharacteristics about) {
        StreamConfigurationMap m = about.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP);
        Size best = null;
        for (Size s : m == null ? new Size[0] : m.getOutputSizes(ImageFormat.YUV_420_888)) {
            boolean fits = s.getWidth() <= WIDEST && s.getHeight() <= HIGHEST;
            if (fits && (best == null || s.getWidth() * s.getHeight() > best.getWidth() * best.getHeight()))
                best = s;
        }
        if (best == null)
            throw new IllegalStateException("no size that fits");
        return best;
    }

    private static synchronized void ended(int mine, String why) {
        if (mine != round)
            return;
        close();
        state = why;
    }

    private static void close() {
        shut();
        state = "off";
        main.post(() -> {
            synchronized (Camera.class) {
                if (state.equals("off") || state.equals("refused"))
                    SyncService.filming(false);
            }
        });
    }

    private static void shut() {
        round++;
        if (held != null)
            held.disable();
        if (device != null)
            device.close();
        if (reader != null)
            reader.close();
        if (thread != null)
            thread.quitSafely();
        held = null;
        device = null;
        reader = null;
        thread = null;
    }
}
