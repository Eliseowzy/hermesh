#include <jni.h>
#include <string.h>
#include "../../mobile/office/office.h"

JNIEXPORT jbyteArray JNICALL Java_io_hermesh_android_her_OfficeDevice_render(
    JNIEnv *env, jobject self, jbyteArray source, jbyteArray request) {
    jsize len = (*env)->GetArrayLength(env, source);
    jsize size = (*env)->GetArrayLength(env, request);
    jbyte *doc = (*env)->GetByteArrayElements(env, source, NULL);
    if (!doc) return NULL;
    jbyte *params = (*env)->GetByteArrayElements(env, request, NULL);
    char *result = NULL;
    if (params) {
        result = hermesh_office_preview((const uint8_t *)doc, len, (const uint8_t *)params, size);
        (*env)->ReleaseByteArrayElements(env, request, params, JNI_ABORT);
    }
    (*env)->ReleaseByteArrayElements(env, source, doc, JNI_ABORT);
    if (!result) return NULL;
    size_t bytes = strlen(result);
    jbyteArray out = bytes <= INT32_MAX ? (*env)->NewByteArray(env, (jsize)bytes) : NULL;
    if (out) (*env)->SetByteArrayRegion(env, out, 0, (jsize)bytes, (const jbyte *)result);
    hermesh_office_free(result);
    return out;
}
