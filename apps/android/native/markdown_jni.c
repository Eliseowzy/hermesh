// Markdown parsing for the app (docs/android-plan.md §8.1): the same swift-cmark as iOS, with swift-markdown's
// options and extensions, its tree handed to Kotlin in one buffer (io.hermesh.android.session.CMark).
//
// The buffer is the tree in pre-order, each node: kind, a, b (int32), literal, extra (int32 length + UTF-8 bytes;
// length -1 for none), then its children's count (int32) and the children. Little-endian, as the device is.
#include <jni.h>
#include <stdlib.h>
#include <string.h>
#include "cmark-gfm.h"
#include "cmark-gfm-core-extensions.h"

// Node kinds, as CMark.kt numbers them. Extension nodes (tables, strikethrough) have types registered at run time,
// so they are told apart by name.
enum {
    K_DOCUMENT, K_BLOCK_QUOTE, K_LIST, K_ITEM, K_CODE_BLOCK, K_HTML_BLOCK, K_PARAGRAPH, K_HEADING, K_THEMATIC_BREAK,
    K_TEXT, K_SOFTBREAK, K_LINEBREAK, K_CODE, K_HTML_INLINE, K_EMPH, K_STRONG, K_LINK, K_IMAGE,
    K_TABLE, K_TABLE_HEADER, K_TABLE_ROW, K_TABLE_CELL, K_STRIKETHROUGH, K_OTHER,
};

static int kind(cmark_node *n) {
    switch (cmark_node_get_type(n)) {
    case CMARK_NODE_DOCUMENT: return K_DOCUMENT;
    case CMARK_NODE_BLOCK_QUOTE: return K_BLOCK_QUOTE;
    case CMARK_NODE_LIST: return K_LIST;
    case CMARK_NODE_ITEM: return K_ITEM;
    case CMARK_NODE_CODE_BLOCK: return K_CODE_BLOCK;
    case CMARK_NODE_HTML_BLOCK: return K_HTML_BLOCK;
    case CMARK_NODE_PARAGRAPH: return K_PARAGRAPH;
    case CMARK_NODE_HEADING: return K_HEADING;
    case CMARK_NODE_THEMATIC_BREAK: return K_THEMATIC_BREAK;
    case CMARK_NODE_TEXT: return K_TEXT;
    case CMARK_NODE_SOFTBREAK: return K_SOFTBREAK;
    case CMARK_NODE_LINEBREAK: return K_LINEBREAK;
    case CMARK_NODE_CODE: return K_CODE;
    case CMARK_NODE_HTML_INLINE: return K_HTML_INLINE;
    case CMARK_NODE_EMPH: return K_EMPH;
    case CMARK_NODE_STRONG: return K_STRONG;
    case CMARK_NODE_LINK: return K_LINK;
    case CMARK_NODE_IMAGE: return K_IMAGE;
    default: break;
    }
    const char *t = cmark_node_get_type_string(n);
    if (!t) return K_OTHER;
    if (!strcmp(t, "table")) return K_TABLE;
    if (!strcmp(t, "table_header")) return K_TABLE_HEADER;
    if (!strcmp(t, "table_row")) return K_TABLE_ROW;
    if (!strcmp(t, "table_cell")) return K_TABLE_CELL;
    if (!strcmp(t, "strikethrough")) return K_STRIKETHROUGH;
    return K_OTHER;
}

typedef struct { unsigned char *p; size_t n, cap; int failed; } buf;

static void put(buf *b, const void *d, size_t n) {
    if (b->failed) return;
    if (b->n + n > b->cap) {
        size_t cap = (b->n + n) * 2 + 256;
        unsigned char *p = realloc(b->p, cap);
        if (!p) { b->failed = 1; return; }
        b->p = p;
        b->cap = cap;
    }
    memcpy(b->p + b->n, d, n);
    b->n += n;
}
static void put32(buf *b, int v) { put(b, &v, 4); }
static void putstr(buf *b, const char *s, int len) {
    if (!s) { put32(b, -1); return; }
    int n = len >= 0 ? len : (int)strlen(s);
    put32(b, n);
    if (n > 0) put(b, s, (size_t)n);
}

static void ser(buf *b, cmark_node *n) {
    int k = kind(n), a = 0, c = 0;
    const char *lit = cmark_node_get_literal(n), *extra = NULL;
    int extraLen = -1;
    switch (k) {
    case K_HEADING: a = cmark_node_get_heading_level(n); break;
    case K_LIST:
        a = cmark_node_get_list_type(n) == CMARK_ORDERED_LIST;
        c = cmark_node_get_list_start(n);
        break;
    case K_ITEM:
        // A task list item: 1 checked, 0 not; -1 a plain item.
        a = strcmp(cmark_node_get_type_string(n), "tasklist") ? -1 : cmark_gfm_extensions_get_tasklist_item_checked(n) ? 1 : 0;
        break;
    case K_CODE_BLOCK: extra = cmark_node_get_fence_info(n); break;
    case K_LINK: case K_IMAGE: extra = cmark_node_get_url(n); break;
    case K_TABLE:
        // Its columns' alignments, one byte each: 'l', 'c', 'r', or 0.
        a = cmark_gfm_extensions_get_table_columns(n);
        extra = (const char *)cmark_gfm_extensions_get_table_alignments(n);
        extraLen = extra ? a : -1;
        break;
    default: break;
    }
    put32(b, k);
    put32(b, a);
    put32(b, c);
    putstr(b, lit, -1);
    putstr(b, extra, extraLen);
    int kids = 0;
    for (cmark_node *x = cmark_node_first_child(n); x; x = cmark_node_next(x)) kids++;
    put32(b, kids);
    for (cmark_node *x = cmark_node_first_child(n); x; x = cmark_node_next(x)) ser(b, x);
}

JNIEXPORT jbyteArray JNICALL Java_io_hermesh_android_session_CMark_parseTree(JNIEnv *e, jclass cls, jbyteArray src) {
    (void)cls;
    cmark_gfm_core_extensions_ensure_registered();
    jsize n = (*e)->GetArrayLength(e, src);
    jbyte *p = (*e)->GetByteArrayElements(e, src, NULL);
    if (!p) return NULL;
    // As swift-markdown's Document(parsing:): table spans and smart punctuation, with its three extensions.
    cmark_parser *ps = cmark_parser_new(CMARK_OPT_TABLE_SPANS | CMARK_OPT_SMART);
    const char *exts[] = {"table", "strikethrough", "tasklist"};
    for (int i = 0; i < 3; i++) cmark_parser_attach_syntax_extension(ps, cmark_find_syntax_extension(exts[i]));
    cmark_parser_feed(ps, (const char *)p, (size_t)n);
    cmark_node *doc = cmark_parser_finish(ps);
    cmark_parser_free(ps);
    (*e)->ReleaseByteArrayElements(e, src, p, JNI_ABORT);
    if (!doc) return NULL;
    buf b = {0};
    ser(&b, doc);
    cmark_node_free(doc);
    if (b.failed) { free(b.p); return NULL; }
    jbyteArray out = (*e)->NewByteArray(e, (jsize)b.n);
    if (out) (*e)->SetByteArrayRegion(e, out, 0, (jsize)b.n, (jbyte *)b.p);
    free(b.p);
    return out;
}
