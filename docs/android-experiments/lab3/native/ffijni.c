#include <jni.h>
#include <pthread.h>
#include <stdlib.h>
#include "libffilab.h"

#define FN(name) Java_io_hermesh_lab3_Ffi_##name
static JavaVM *vm; static jclass cls; static jmethodID onFrame; static pthread_key_t key;

static void detach(void *p) { (*vm)->DetachCurrentThread(vm); }

// Called on a Go thread: attach it once (detached when the thread ends), then hand the frame to Java.
static void frame(int id, void *data, int len) {
    JNIEnv *env;
    if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
        (*vm)->AttachCurrentThreadAsDaemon(vm, &env, NULL);
        pthread_setspecific(key, (void *)1);
    }
    jbyteArray a = (*env)->NewByteArray(env, len);
    (*env)->SetByteArrayRegion(env, a, 0, len, data);
    (*env)->CallStaticVoidMethod(env, cls, onFrame, id, a);
    (*env)->DeleteLocalRef(env, a);
}

JNIEXPORT jint JNI_OnLoad(JavaVM *v, void *r) {
    vm = v; JNIEnv *env; (*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6);
    cls = (*env)->NewGlobalRef(env, (*env)->FindClass(env, "io/hermesh/lab3/Ffi"));
    onFrame = (*env)->GetStaticMethodID(env, cls, "onFrame", "(I[B)V");
    pthread_key_create(&key, detach);
    LabSetCallback(frame);
    return JNI_VERSION_1_6;
}
JNIEXPORT void JNICALL FN(start)(JNIEnv *e, jclass c, jint n, jint perSec, jint size, jint mode) { LabStart(n, perSec, size, mode); }
JNIEXPORT void JNICALL FN(stop)(JNIEnv *e, jclass c) { LabStop(); }
JNIEXPORT jint JNICALL FN(goroutines)(JNIEnv *e, jclass c) { return LabGoroutines(); }
JNIEXPORT jint JNICALL FN(next)(JNIEnv *e, jclass c, jint id, jbyteArray out) {
    jsize cap = (*e)->GetArrayLength(e, out); char buf[4096];
    int n = LabNext(id, buf, cap < 4096 ? cap : 4096);
    if (n > 0) (*e)->SetByteArrayRegion(e, out, 0, n < cap ? n : cap, (jbyte *)buf);
    return n;
}
JNIEXPORT jint JNICALL FN(tryNext)(JNIEnv *e, jclass c, jint id, jbyteArray out) {
    jsize cap = (*e)->GetArrayLength(e, out); char buf[4096];
    int n = LabTryNext(id, buf, cap < 4096 ? cap : 4096);
    if (n > 0) (*e)->SetByteArrayRegion(e, out, 0, n < cap ? n : cap, (jbyte *)buf);
    return n;
}
// The stream's id in the high 32 bits, the frame's length in the low; 0 at the end.
JNIEXPORT jlong JNICALL FN(nextAny)(JNIEnv *e, jclass c, jbyteArray out) {
    jsize cap = (*e)->GetArrayLength(e, out); char buf[4096]; int id = 0;
    int n = LabNextAny(&id, buf, cap < 4096 ? cap : 4096);
    if (n > 0) (*e)->SetByteArrayRegion(e, out, 0, n < cap ? n : cap, (jbyte *)buf);
    return ((jlong)id << 32) | (unsigned)n;
}
