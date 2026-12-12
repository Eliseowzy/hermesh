#include <jni.h>
#include <stdlib.h>
#include <string.h>
#include "_cgo_export.h"
JNIEXPORT jbyteArray JNICALL Java_io_hermesh_netlab_Native_run(JNIEnv *env, jclass c, jbyteArray jarg) {
  jsize n = (*env)->GetArrayLength(env, jarg);
  char *a = malloc(n + 1); (*env)->GetByteArrayRegion(env, jarg, 0, n, (jbyte *)a); a[n] = 0;
  char *r = netlabRun(a); free(a);
  jsize m = (jsize)strlen(r); jbyteArray out = (*env)->NewByteArray(env, m);
  (*env)->SetByteArrayRegion(env, out, 0, m, (const jbyte *)r); free(r);
  return out;
}
