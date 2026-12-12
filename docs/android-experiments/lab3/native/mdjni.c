// R2: three ways to hand cmark's tree to Java.
#include <jni.h>
#include <stdlib.h>
#include <string.h>
#include "cmark-gfm.h"
#include "cmark-gfm-core-extensions.h"

#define FN(name) Java_io_hermesh_lab3_Md_##name

static cmark_node *parse(JNIEnv *e, jbyteArray src) {
    cmark_gfm_core_extensions_ensure_registered();
    jsize n = (*e)->GetArrayLength(e, src);
    jbyte *p = (*e)->GetByteArrayElements(e, src, NULL);
    cmark_parser *ps = cmark_parser_new(CMARK_OPT_TABLE_SPANS | CMARK_OPT_SMART);
    const char *exts[] = {"table", "strikethrough", "tasklist"};
    for (int i = 0; i < 3; i++) cmark_parser_attach_syntax_extension(ps, cmark_find_syntax_extension(exts[i]));
    cmark_parser_feed(ps, (const char *)p, n);
    cmark_node *doc = cmark_parser_finish(ps);
    cmark_parser_free(ps);
    (*e)->ReleaseByteArrayElements(e, src, p, JNI_ABORT);
    return doc;
}
static int extra(cmark_node *n) {
    switch (cmark_node_get_type(n)) {
    case CMARK_NODE_HEADING: return cmark_node_get_heading_level(n);
    case CMARK_NODE_LIST: return cmark_node_get_list_type(n) == CMARK_ORDERED_LIST ? cmark_node_get_list_start(n) : -1;
    default: return 0;
    }
}
static const char *second(cmark_node *n) {
    switch (cmark_node_get_type(n)) {
    case CMARK_NODE_LINK: case CMARK_NODE_IMAGE: return cmark_node_get_url(n);
    case CMARK_NODE_CODE_BLOCK: return cmark_node_get_fence_info(n);
    default: return NULL;
    }
}

// 0. Parse only: how many nodes.
static int count(cmark_node *n) { int c = 1; for (cmark_node *k = cmark_node_first_child(n); k; k = cmark_node_next(k)) c += count(k); return c; }
JNIEXPORT jint JNICALL FN(parseOnly)(JNIEnv *e, jclass c, jbyteArray src) { cmark_node *d = parse(e, src); int n = count(d); cmark_node_free(d); return n; }

// 1. One buffer: the tree in pre-order, read back in Java.
typedef struct { unsigned char *p; size_t n, cap; } buf;
static void put(buf *b, const void *d, size_t n) { if (b->n + n > b->cap) { b->cap = (b->n + n) * 2 + 256; b->p = realloc(b->p, b->cap); } memcpy(b->p + b->n, d, n); b->n += n; }
static void put32(buf *b, int v) { put(b, &v, 4); }
static void putstr(buf *b, const char *s) { int n = s ? (int)strlen(s) : -1; put32(b, n); if (n > 0) put(b, s, n); }
static void ser(buf *b, cmark_node *n) {
    put32(b, cmark_node_get_type(n)); put32(b, extra(n)); putstr(b, cmark_node_get_literal(n)); putstr(b, second(n));
    int kids = 0; for (cmark_node *k = cmark_node_first_child(n); k; k = cmark_node_next(k)) kids++;
    put32(b, kids);
    for (cmark_node *k = cmark_node_first_child(n); k; k = cmark_node_next(k)) ser(b, k);
}
JNIEXPORT jbyteArray JNICALL FN(parseBinary)(JNIEnv *e, jclass c, jbyteArray src) {
    cmark_node *d = parse(e, src); buf b = {0}; ser(&b, d); cmark_node_free(d);
    jbyteArray out = (*e)->NewByteArray(e, b.n); (*e)->SetByteArrayRegion(e, out, 0, b.n, (jbyte *)b.p); free(b.p); return out;
}

// 2. Callbacks: C walks the tree and calls the Java builder for each node. Text goes as bytes:
// NewStringUTF takes "modified UTF-8" and rejects emoji and other 4-byte sequences.
static jmethodID enter, leave;
static jbyteArray bytes(JNIEnv *e, const char *s) { if (!s) return NULL; jsize n = strlen(s); jbyteArray a = (*e)->NewByteArray(e, n); (*e)->SetByteArrayRegion(e, a, 0, n, (const jbyte *)s); return a; }
static void walk(JNIEnv *e, jobject builder, cmark_node *n) {
    jbyteArray lit = bytes(e, cmark_node_get_literal(n)), sec = bytes(e, second(n));
    (*e)->CallVoidMethod(e, builder, enter, (jint)cmark_node_get_type(n), (jint)extra(n), lit, sec);
    if (lit) (*e)->DeleteLocalRef(e, lit);
    if (sec) (*e)->DeleteLocalRef(e, sec);
    for (cmark_node *k = cmark_node_first_child(n); k; k = cmark_node_next(k)) walk(e, builder, k);
    (*e)->CallVoidMethod(e, builder, leave);
}
JNIEXPORT void JNICALL FN(parseCallbacks)(JNIEnv *e, jclass c, jbyteArray src, jobject builder) {
    if (!enter) { jclass bc = (*e)->GetObjectClass(e, builder); enter = (*e)->GetMethodID(e, bc, "enter", "(II[B[B)V"); leave = (*e)->GetMethodID(e, bc, "leave", "()V"); }
    cmark_node *d = parse(e, src); walk(e, builder, d); cmark_node_free(d);
}

// 3. Handles: Java walks the C tree, one JNI call per question.
JNIEXPORT jlong JNICALL FN(parse)(JNIEnv *e, jclass c, jbyteArray src) { return (jlong)(intptr_t)parse(e, src); }
JNIEXPORT void JNICALL FN(free)(JNIEnv *e, jclass c, jlong n) { cmark_node_free((cmark_node *)(intptr_t)n); }
JNIEXPORT jlong JNICALL FN(firstChild)(JNIEnv *e, jclass c, jlong n) { return (jlong)(intptr_t)cmark_node_first_child((cmark_node *)(intptr_t)n); }
JNIEXPORT jlong JNICALL FN(next)(JNIEnv *e, jclass c, jlong n) { return (jlong)(intptr_t)cmark_node_next((cmark_node *)(intptr_t)n); }
JNIEXPORT jint JNICALL FN(type)(JNIEnv *e, jclass c, jlong n) { return cmark_node_get_type((cmark_node *)(intptr_t)n); }
JNIEXPORT jint JNICALL FN(extra)(JNIEnv *e, jclass c, jlong n) { return extra((cmark_node *)(intptr_t)n); }
JNIEXPORT jbyteArray JNICALL FN(literal)(JNIEnv *e, jclass c, jlong n) { return bytes(e, cmark_node_get_literal((cmark_node *)(intptr_t)n)); }
JNIEXPORT jbyteArray JNICALL FN(second)(JNIEnv *e, jclass c, jlong n) { return bytes(e, second((cmark_node *)(intptr_t)n)); }
