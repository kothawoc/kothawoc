// The pictures of this phone's screen. Android draws them into a surface that
// Screen.java asks for here, and Go takes them out.
#include <android/native_window_jni.h>
#include <jni.h>
#include <media/NdkImageReader.h>
#include <pthread.h>
#include <stdlib.h>
#include "pictures_android.h"

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static AImageReader *reader;
static AImage *image; // the newest
static int64_t number;

static void clear(void) {
    if (image)
        AImage_delete(image);
    if (reader)
        AImageReader_delete(reader);
    image = NULL;
    reader = NULL;
}

// Before this, nothing may draw into the last one any more.
JNIEXPORT jobject JNICALL Java_io_github_kothawoc_app_Screen_surface(JNIEnv *env, jclass c, jint w, jint h) {
    ANativeWindow *win = NULL;
    jobject s = NULL;
    pthread_mutex_lock(&lock);
    clear();
    if (w > 0 && AImageReader_newWithUsage(w, h, AIMAGE_FORMAT_RGBA_8888, AHARDWAREBUFFER_USAGE_CPU_READ_OFTEN, 3, &reader) == AMEDIA_OK
        && AImageReader_getWindow(reader, &win) == AMEDIA_OK)
        s = ANativeWindow_toSurface(env, win);
    pthread_mutex_unlock(&lock);
    return s;
}

// The colours are in another order than wanted.
static void row(const uint32_t *restrict in, uint32_t *restrict out, int w) {
    for (int x = 0; x < w; x++) {
        uint32_t p = in[x];
        out[x] = (p & 0xff00ff00) | (p & 0xff) << 16 | (p >> 16 & 0xff);
    }
}

int sg_picture_size(int64_t seen, int *w, int *h) {
    pthread_mutex_lock(&lock);
    AImage *i = NULL;
    if (reader && AImageReader_acquireLatestImage(reader, &i) == AMEDIA_OK && i) {
        if (image)
            AImage_delete(image);
        image = i;
        number++;
    }
    int yes = image && number != seen && AImage_getWidth(image, w) == AMEDIA_OK && AImage_getHeight(image, h) == AMEDIA_OK;
    pthread_mutex_unlock(&lock);
    return yes;
}

int64_t sg_picture_copy(uint8_t *out, int w, int h) {
    int32_t iw = 0, ih = 0, stride = 0;
    uint8_t *p = NULL;
    int n = 0;
    int64_t r = 0;
    pthread_mutex_lock(&lock);
    if (image && AImage_getWidth(image, &iw) == AMEDIA_OK && AImage_getHeight(image, &ih) == AMEDIA_OK && iw == w && ih == h
        && AImage_getPlaneRowStride(image, 0, &stride) == AMEDIA_OK && AImage_getPlaneData(image, 0, &p, &n) == AMEDIA_OK
        && stride >= 4 * w && n >= stride * (h - 1) + 4 * w) {
        for (int y = 0; y < h; y++)
            row((const uint32_t *)(p + (size_t)y * stride), (uint32_t *)(out + (size_t)y * 4 * w), w);
        r = number;
    }
    pthread_mutex_unlock(&lock);
    return r;
}
