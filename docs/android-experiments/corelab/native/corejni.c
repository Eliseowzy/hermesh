// JNI shim over the 12 C functions of cmd/hermesh-mobile, with no logic of its own.
#include <jni.h>
#include <stdlib.h>
#include <string.h>
#include "libhermeshcore.h"

#define FN(name) Java_io_hermesh_corelab_Core_##name

static void throwCore(JNIEnv *env, char *code, char *msg) {
    char buf[1024];
    snprintf(buf, sizeof buf, "%s: %s", code ? code : "unknown", msg ? msg : "");
    if (code) HermeshCoreFree(code);
    if (msg) HermeshCoreFree(msg);
    (*env)->ThrowNew(env, (*env)->FindClass(env, "java/lang/RuntimeException"), buf);
}

JNIEXPORT jstring JNICALL FN(start)(JNIEnv *env, jclass c, jstring dir) {
    const char *d = (*env)->GetStringUTFChars(env, dir, NULL);
    char *r = HermeshCoreStart((char *)d);
    (*env)->ReleaseStringUTFChars(env, dir, d);
    jstring out = (*env)->NewStringUTF(env, r);
    HermeshCoreFree(r);
    return out;
}
JNIEXPORT void JNICALL FN(resume)(JNIEnv *env, jclass c) { HermeshCoreResume(); }
JNIEXPORT void JNICALL FN(pause)(JNIEnv *env, jclass c) { HermeshCorePause(); }
JNIEXPORT void JNICALL FN(networkChanged)(JNIEnv *env, jclass c) { HermeshCoreNetworkChanged(); }
JNIEXPORT void JNICALL FN(pathChanged)(JNIEnv *env, jclass c) { HermeshCorePathChanged(); }
JNIEXPORT void JNICALL FN(setCellular)(JNIEnv *env, jclass c, jint v) { HermeshCoreSetCellular(v); }

JNIEXPORT jbyteArray JNICALL FN(unary)(JNIEnv *env, jclass c, jstring method, jbyteArray req, jint timeoutMs) {
    const char *m = (*env)->GetStringUTFChars(env, method, NULL);
    jsize n = req ? (*env)->GetArrayLength(env, req) : 0;
    jbyte *p = n ? (*env)->GetByteArrayElements(env, req, NULL) : NULL;
    void *out = NULL; int outLen = 0; char *code = NULL, *msg = NULL;
    int rc = HermeshCoreUnary((char *)m, p, n, timeoutMs, &out, &outLen, &code, &msg);
    if (p) (*env)->ReleaseByteArrayElements(env, req, p, JNI_ABORT);
    (*env)->ReleaseStringUTFChars(env, method, m);
    if (rc != 0) { throwCore(env, code, msg); return NULL; }
    jbyteArray res = (*env)->NewByteArray(env, outLen);
    if (outLen) { (*env)->SetByteArrayRegion(env, res, 0, outLen, out); HermeshCoreFreeBytes(out); }
    return res;
}

JNIEXPORT jlong JNICALL FN(streamOpen)(JNIEnv *env, jclass c, jstring method, jbyteArray req) {
    const char *m = (*env)->GetStringUTFChars(env, method, NULL);
    jsize n = req ? (*env)->GetArrayLength(env, req) : 0;
    jbyte *p = n ? (*env)->GetByteArrayElements(env, req, NULL) : NULL;
    jlong id = HermeshCoreStreamOpen((char *)m, p, n);
    if (p) (*env)->ReleaseByteArrayElements(env, req, p, JNI_ABORT);
    (*env)->ReleaseStringUTFChars(env, method, m);
    return id;
}

// A frame, or null at the end of the stream; throws on an error.
JNIEXPORT jbyteArray JNICALL FN(streamNext)(JNIEnv *env, jclass c, jlong id) {
    void *out = NULL; int outLen = 0; char *code = NULL, *msg = NULL;
    int rc = HermeshCoreStreamNext(id, &out, &outLen, &code, &msg);
    if (rc < 0) { throwCore(env, code, msg); return NULL; }
    if (rc == 0) return NULL;
    jbyteArray res = (*env)->NewByteArray(env, outLen);
    if (outLen) { (*env)->SetByteArrayRegion(env, res, 0, outLen, out); HermeshCoreFreeBytes(out); }
    return res;
}
JNIEXPORT void JNICALL FN(streamClose)(JNIEnv *env, jclass c, jlong id) { HermeshCoreStreamClose(id); }
