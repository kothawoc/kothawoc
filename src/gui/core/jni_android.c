// Between the core and SyncService.java and PhoneData.java.
#include <jni.h>
#include <stdlib.h>
#include <string.h>
#include "_cgo_export.h"

static JavaVM *vm;
static jclass service;
static jmethodID showNote, setClipboard, saveDownload;
static jclass phoneData;
static jmethodID phoneCall;

JNIEXPORT jint JNICALL JNI_OnLoad(JavaVM *v, void *unused) {
    JNIEnv *env;
    if ((*v)->GetEnv(v, (void **)&env, JNI_VERSION_1_6) != JNI_OK)
        return JNI_ERR;
    // Threads that Go starts cannot look up the app's classes, so do it here.
    jclass c = (*env)->FindClass(env, "io/github/kothawoc/app/SyncService");
    if (!c)
        return JNI_ERR;
    service = (*env)->NewGlobalRef(env, c);
    showNote = (*env)->GetStaticMethodID(env, c, "showNote", "([B)V");
    setClipboard = (*env)->GetStaticMethodID(env, c, "setClipboard", "([B)V");
    saveDownload = (*env)->GetStaticMethodID(env, c, "saveDownload", "([B)V");
    if (!service || !showNote || !setClipboard || !saveDownload)
        return JNI_ERR;
    c = (*env)->FindClass(env, "io/github/kothawoc/app/PhoneData");
    if (!c)
        return JNI_ERR;
    phoneData = (*env)->NewGlobalRef(env, c);
    phoneCall = (*env)->GetStaticMethodID(env, c, "call", "([B)[B");
    if (!phoneData || !phoneCall)
        return JNI_ERR;
    vm = v;
    return JNI_VERSION_1_6;
}

// Calls a method of SyncService with bytes, as Java strings made from C cannot
// have emoji. Returns whether it worked.
static int call(jmethodID method, const char *data, int size) {
    JNIEnv *env;
    int attached = 0, worked = 0;
    if (!vm)
        return 0;
    if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
        if ((*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK)
            return 0;
        attached = 1;
    }
    jbyteArray b = (*env)->NewByteArray(env, size);
    if (b) {
        (*env)->SetByteArrayRegion(env, b, 0, size, (const jbyte *)data);
        (*env)->CallStaticVoidMethod(env, service, method, b);
        (*env)->DeleteLocalRef(env, b);
        worked = 1;
    }
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
        worked = 0;
    }
    if (attached)
        (*vm)->DetachCurrentThread(vm);
    return worked;
}

void sg_show_note(const char *json, int size) { call(showNote, json, size); }
int sg_set_clipboard(const char *text, int size) { return call(setClipboard, text, size); }
int sg_save_download(const char *path, int size) { return call(saveDownload, path, size); }

// Returns the answer, to be freed, or NULL.
char *sg_phone(const char *json, int size, int *got) {
    JNIEnv *env;
    int attached = 0;
    char *out = NULL;
    if (!vm)
        return NULL;
    if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
        if ((*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK)
            return NULL;
        attached = 1;
    }
    jbyteArray b = (*env)->NewByteArray(env, size), r = NULL;
    if (b) {
        (*env)->SetByteArrayRegion(env, b, 0, size, (const jbyte *)json);
        r = (*env)->CallStaticObjectMethod(env, phoneData, phoneCall, b);
        (*env)->DeleteLocalRef(env, b);
    }
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
    } else if (r) {
        *got = (*env)->GetArrayLength(env, r);
        out = malloc(*got + 1);
        if (out)
            (*env)->GetByteArrayRegion(env, r, 0, *got, (jbyte *)out);
    }
    if (r)
        (*env)->DeleteLocalRef(env, r);
    if (attached)
        (*vm)->DetachCurrentThread(vm);
    return out;
}

JNIEXPORT void JNICALL Java_io_github_kothawoc_app_PhoneData_changed(JNIEnv *env, jclass c) { sg_phone_changed(); }

JNIEXPORT jstring JNICALL Java_io_github_kothawoc_app_SyncService_startCore(JNIEnv *env, jclass c, jstring options) {
    const char *s = (*env)->GetStringUTFChars(env, options, NULL);
    if (!s)
        return NULL; // out of memory: Java throws
    char *error = sg_start((char *)s, NULL, NULL);
    (*env)->ReleaseStringUTFChars(env, options, s);
    if (!error)
        return NULL;
    jstring r = (*env)->NewStringUTF(env, error);
    sg_free(error);
    return r;
}

JNIEXPORT void JNICALL Java_io_github_kothawoc_app_SyncService_stopCore(JNIEnv *env, jclass c) { sg_stop(); }

JNIEXPORT void JNICALL Java_io_github_kothawoc_app_SyncService_setLanguage(JNIEnv *env, jclass c, jstring code) {
    const char *s = (*env)->GetStringUTFChars(env, code, NULL);
    if (s) {
        sg_language((char *)s);
        (*env)->ReleaseStringUTFChars(env, code, s);
    }
}

JNIEXPORT void JNICALL Java_io_github_kothawoc_app_SyncService_setNetworks(JNIEnv *env, jclass c, jstring json) {
    const char *s = (*env)->GetStringUTFChars(env, json, NULL);
    if (s) {
        sg_networks((char *)s);
        (*env)->ReleaseStringUTFChars(env, json, s);
    }
}

static char *copyBytes(JNIEnv *env, jbyteArray a) {
    const jsize n = (*env)->GetArrayLength(env, a);
    char *s = malloc(n + 1);
    if (s) {
        (*env)->GetByteArrayRegion(env, a, 0, n, (jbyte *)s);
        s[n] = 0;
    }
    return s;
}

static jbyteArray giveBytes(JNIEnv *env, char *s) {
    if (!s)
        return NULL;
    const jsize n = strlen(s);
    jbyteArray a = (*env)->NewByteArray(env, n);
    if (a)
        (*env)->SetByteArrayRegion(env, a, 0, n, (const jbyte *)s);
    sg_free(s);
    return a;
}

JNIEXPORT jbyteArray JNICALL Java_io_github_kothawoc_app_ShareActivity_request(JNIEnv *env, jclass c, jbyteArray json) {
    char *s = copyBytes(env, json);
    jbyteArray r = s ? giveBytes(env, sg_request(s)) : NULL;
    free(s);
    return r;
}

JNIEXPORT jbyteArray JNICALL Java_io_github_kothawoc_app_ShareActivity_sendFile(JNIEnv *env, jclass c, jint fd, jbyteArray name, jbyteArray id) {
    char *n = copyBytes(env, name), *i = copyBytes(env, id);
    jbyteArray r = giveBytes(env, sg_send_fd(fd, n ? n : "", i ? i : ""));
    free(n);
    free(i);
    return r;
}
