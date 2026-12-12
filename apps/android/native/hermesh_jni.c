// JNI shim over the C functions of cmd/hermesh-mobile (libhermeshcore.so), with no logic of its own: the Kotlin side
// is io.hermesh.android.CoreJNI. Text crosses as UTF-8 byte arrays, never through NewStringUTF, which takes modified
// UTF-8 only and aborts the process on a four-byte character such as an emoji.
#include <jni.h>
#include <stdlib.h>
#include <string.h>
#include "libhermeshcore.h"

#define FN(name) Java_io_hermesh_android_CoreJNI_##name

// A NUL-terminated copy of a byte array (method names, paths), or NULL.
static char *cstr(JNIEnv *env, jbyteArray a) {
    jsize n = (*env)->GetArrayLength(env, a);
    char *s = malloc((size_t)n + 1);
    if (!s) return NULL;
    (*env)->GetByteArrayRegion(env, a, 0, n, (jbyte *)s);
    s[n] = 0;
    return s;
}

static jbyteArray bytes(JNIEnv *env, const void *p, jsize n) {
    jbyteArray a = (*env)->NewByteArray(env, n);
    if (a && n) (*env)->SetByteArrayRegion(env, a, 0, n, p);
    return a;
}

// Throws io.hermesh.android.CoreError(code, message) and frees both.
static void throwCore(JNIEnv *env, char *code, char *msg) {
    const char *c = code ? code : "unknown", *m = msg ? msg : "";
    jbyteArray jc = bytes(env, c, (jsize)strlen(c)), jm = bytes(env, m, (jsize)strlen(m));
    if (code) HermeshCoreFree(code);
    if (msg) HermeshCoreFree(msg);
    jclass cls = (*env)->FindClass(env, "io/hermesh/android/CoreError");
    jmethodID init = (*env)->GetMethodID(env, cls, "<init>", "([B[B)V");
    (*env)->Throw(env, (jthrowable)(*env)->NewObject(env, cls, init, jc, jm));
}

JNIEXPORT jbyteArray JNICALL FN(start)(JNIEnv *env, jclass c, jbyteArray dir) {
    char *d = cstr(env, dir);
    char *r = HermeshCoreStart(d);
    free(d);
    if (!r) return NULL;
    jbyteArray out = bytes(env, r, (jsize)strlen(r));
    HermeshCoreFree(r);
    return out;
}

JNIEXPORT jint JNICALL FN(setFileKey)(JNIEnv *env, jclass c, jbyteArray key) {
    jsize n = (*env)->GetArrayLength(env, key);
    jbyte *p = (*env)->GetByteArrayElements(env, key, NULL);
    int rc = HermeshCoreSetFileKey(p, n);
    // JNI_ABORT: nothing to copy back; the copy (if any) is wiped by the VM's release.
    (*env)->ReleaseByteArrayElements(env, key, p, JNI_ABORT);
    return rc;
}

JNIEXPORT void JNICALL FN(resume)(JNIEnv *env, jclass c) { HermeshCoreResume(); }
JNIEXPORT void JNICALL FN(pause)(JNIEnv *env, jclass c) { HermeshCorePause(); }
JNIEXPORT void JNICALL FN(networkChanged)(JNIEnv *env, jclass c) { HermeshCoreNetworkChanged(); }
JNIEXPORT void JNICALL FN(pathChanged)(JNIEnv *env, jclass c) { HermeshCorePathChanged(); }
JNIEXPORT void JNICALL FN(setCellular)(JNIEnv *env, jclass c, jboolean v) { HermeshCoreSetCellular(v ? 1 : 0); }

JNIEXPORT jbyteArray JNICALL FN(unary)(JNIEnv *env, jclass c, jbyteArray method, jbyteArray req, jint timeoutMs) {
    char *m = cstr(env, method);
    jsize n = (*env)->GetArrayLength(env, req);
    jbyte *p = n ? (*env)->GetByteArrayElements(env, req, NULL) : NULL;
    void *out = NULL;
    int outLen = 0;
    char *code = NULL, *msg = NULL;
    int rc = HermeshCoreUnary(m, p, n, timeoutMs, &out, &outLen, &code, &msg);
    if (p) (*env)->ReleaseByteArrayElements(env, req, p, JNI_ABORT);
    free(m);
    if (rc != 0) {
        if (out) HermeshCoreFreeBytes(out);
        throwCore(env, code, msg);
        return NULL;
    }
    jbyteArray res = bytes(env, out, outLen);
    if (out) HermeshCoreFreeBytes(out);
    return res;
}

JNIEXPORT jlong JNICALL FN(streamOpen)(JNIEnv *env, jclass c, jbyteArray method, jbyteArray req) {
    char *m = cstr(env, method);
    jsize n = (*env)->GetArrayLength(env, req);
    jbyte *p = n ? (*env)->GetByteArrayElements(env, req, NULL) : NULL;
    jlong id = HermeshCoreStreamOpen(m, p, n);
    if (p) (*env)->ReleaseByteArrayElements(env, req, p, JNI_ABORT);
    free(m);
    return id;
}

// A frame, or null at the end of the stream; throws CoreError. Blocks until one comes.
JNIEXPORT jbyteArray JNICALL FN(streamNext)(JNIEnv *env, jclass c, jlong id) {
    void *out = NULL;
    int outLen = 0;
    char *code = NULL, *msg = NULL;
    int rc = HermeshCoreStreamNext(id, &out, &outLen, &code, &msg);
    if (rc < 0) {
        if (out) HermeshCoreFreeBytes(out);
        throwCore(env, code, msg);
        return NULL;
    }
    if (rc == 0) {
        if (out) HermeshCoreFreeBytes(out);
        return NULL;
    }
    jbyteArray res = bytes(env, out, outLen);
    if (out) HermeshCoreFreeBytes(out);
    return res;
}

JNIEXPORT void JNICALL FN(streamClose)(JNIEnv *env, jclass c, jlong id) { HermeshCoreStreamClose(id); }
