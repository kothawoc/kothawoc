// Between the core and SyncService.java and PhoneData.java.
#include <jni.h>
#include <stdlib.h>
#include "_cgo_export.h"

static JavaVM *vm;
static jclass service;
static jmethodID showNote;
static jclass phoneData;
static jmethodID phoneCall;

JNIEXPORT jint JNICALL JNI_OnLoad(JavaVM *v, void *unused) {
    JNIEnv *env;
    if ((*v)->GetEnv(v, (void **)&env, JNI_VERSION_1_6) != JNI_OK)
        return JNI_ERR;
    // Threads that Go starts cannot look up the app's classes, so do it here.
    jclass c = (*env)->FindClass(env, "personalsync/app/SyncService");
    if (!c)
        return JNI_ERR;
    service = (*env)->NewGlobalRef(env, c);
    showNote = (*env)->GetStaticMethodID(env, c, "showNote", "([B)V");
    if (!service || !showNote)
        return JNI_ERR;
    c = (*env)->FindClass(env, "personalsync/app/PhoneData");
    if (!c)
        return JNI_ERR;
    phoneData = (*env)->NewGlobalRef(env, c);
    phoneCall = (*env)->GetStaticMethodID(env, c, "call", "([B)[B");
    if (!phoneData || !phoneCall)
        return JNI_ERR;
    vm = v;
    return JNI_VERSION_1_6;
}

// The text goes as bytes, as Java strings made from C cannot have emoji.
void sg_show_note(const char *json, int size) {
    JNIEnv *env;
    int attached = 0;
    if (!vm)
        return;
    if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
        if ((*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK)
            return;
        attached = 1;
    }
    jbyteArray b = (*env)->NewByteArray(env, size);
    if (b) {
        (*env)->SetByteArrayRegion(env, b, 0, size, (const jbyte *)json);
        (*env)->CallStaticVoidMethod(env, service, showNote, b);
        (*env)->DeleteLocalRef(env, b);
    }
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionDescribe(env);
        (*env)->ExceptionClear(env);
    }
    if (attached)
        (*vm)->DetachCurrentThread(vm);
}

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

JNIEXPORT void JNICALL Java_personalsync_app_PhoneData_changed(JNIEnv *env, jclass c) { sg_phone_changed(); }

JNIEXPORT jstring JNICALL Java_personalsync_app_SyncService_startCore(JNIEnv *env, jclass c, jstring options) {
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

JNIEXPORT void JNICALL Java_personalsync_app_SyncService_stopCore(JNIEnv *env, jclass c) { sg_stop(); }

JNIEXPORT void JNICALL Java_personalsync_app_SyncService_setNetworks(JNIEnv *env, jclass c, jstring json) {
    const char *s = (*env)->GetStringUTFChars(env, json, NULL);
    if (s) {
        sg_networks((char *)s);
        (*env)->ReleaseStringUTFChars(env, json, s);
    }
}
