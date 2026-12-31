// What SyncService.java calls.
#include <jni.h>
#include <stdlib.h>
#include "_cgo_export.h"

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
