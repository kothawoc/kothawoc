// The pictures of this phone's camera. Camera.java gives them, and Go takes them.
#include <jni.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include "camera_android.h"

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static uint8_t *pix;
static int width, height;
static int64_t number;

static inline uint8_t byte(int v) { return v < 0 ? 0 : v > 255 ? 255 : v; }

// turn says by how many degrees, clockwise, it has to be turned to be upright.
JNIEXPORT void JNICALL Java_io_github_kothawoc_app_Camera_frame(JNIEnv *env, jclass c, jobject by, jobject bu, jobject bv, jint rowY, jint rowC, jint stepC, jint w, jint h, jint turn) {
    const uint8_t *y = (*env)->GetDirectBufferAddress(env, by), *u = (*env)->GetDirectBufferAddress(env, bu), *v = (*env)->GetDirectBufferAddress(env, bv);
    if (!y || !u || !v || w < 2 || h < 2 || w > 4096 || h > 4096 || rowY < w || stepC < 1 || rowC < stepC * ((w + 1) / 2 - 1) + 1) return;
    jlong colour = (jlong)rowC * ((h + 1) / 2 - 1) + (jlong)stepC * ((w + 1) / 2 - 1) + 1;
    if ((*env)->GetDirectBufferCapacity(env, by) < (jlong)rowY * (h - 1) + w || (*env)->GetDirectBufferCapacity(env, bu) < colour || (*env)->GetDirectBufferCapacity(env, bv) < colour) return;
    int side = turn == 90 || turn == 270, ow = side ? h : w, oh = side ? w : h;
    // Where the first point is from, and how that moves to the right and down.
    int x0 = turn == 180 || turn == 270 ? w - 1 : 0, y0 = turn == 90 || turn == 180 ? h - 1 : 0;
    int rx = turn == 0 ? 1 : turn == 180 ? -1 : 0, ry = turn == 90 ? -1 : turn == 270 ? 1 : 0;
    int dx = turn == 90 ? 1 : turn == 270 ? -1 : 0, dy = turn == 0 ? 1 : turn == 180 ? -1 : 0;
    pthread_mutex_lock(&lock);
    if (ow != width || oh != height) {
        free(pix);
        pix = malloc((size_t)ow * oh * 4);
        width = pix ? ow : 0;
        height = pix ? oh : 0;
    }
    if (pix) {
        uint8_t *o = pix;
        for (int j = 0; j < oh; j++) {
            int sx = x0 + dx * j, sy = y0 + dy * j;
            for (int i = 0; i < ow; i++, o += 4, sx += rx, sy += ry) {
                size_t at = (size_t)(sy >> 1) * rowC + (size_t)(sx >> 1) * stepC;
                int l = y[(size_t)sy * rowY + sx], cb = u[at] - 128, cr = v[at] - 128;
                o[0] = byte(l + (454 * cb >> 8));
                o[1] = byte(l - ((88 * cb + 183 * cr) >> 8));
                o[2] = byte(l + (359 * cr >> 8));
                o[3] = 255;
            }
        }
        number++;
    }
    pthread_mutex_unlock(&lock);
}

int sg_camera_size(int64_t seen, int *w, int *h) {
    pthread_mutex_lock(&lock);
    int yes = pix && number != seen;
    *w = width;
    *h = height;
    pthread_mutex_unlock(&lock);
    return yes;
}

int64_t sg_camera_copy(uint8_t *out, int w, int h) {
    int64_t n = 0;
    pthread_mutex_lock(&lock);
    if (pix && w == width && h == height) {
        memcpy(out, pix, (size_t)w * h * 4);
        n = number;
    }
    pthread_mutex_unlock(&lock);
    return n;
}
