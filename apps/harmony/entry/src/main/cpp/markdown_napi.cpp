// Markdown parsing via swift-cmark 0.9.0 with GFM table, strikethrough, tasklist, and smart punctuation,
// serialized into one pre-order little-endian ArrayBuffer identical to apps/android/native/markdown_jni.c.
#include "napi_common.h"
#include <cstdlib>
#include <cstring>
#include <mutex>

extern "C" {
#include "cmark-gfm.h"
#include "cmark-gfm-core-extensions.h"
}

namespace {

enum {
    K_DOCUMENT = 0,
    K_BLOCK_QUOTE = 1,
    K_LIST = 2,
    K_ITEM = 3,
    K_CODE_BLOCK = 4,
    K_HTML_BLOCK = 5,
    K_PARAGRAPH = 6,
    K_HEADING = 7,
    K_THEMATIC_BREAK = 8,
    K_TEXT = 9,
    K_SOFTBREAK = 10,
    K_LINEBREAK = 11,
    K_CODE = 12,
    K_HTML_INLINE = 13,
    K_EMPH = 14,
    K_STRONG = 15,
    K_LINK = 16,
    K_IMAGE = 17,
    K_TABLE = 18,
    K_TABLE_HEADER = 19,
    K_TABLE_ROW = 20,
    K_TABLE_CELL = 21,
    K_STRIKETHROUGH = 22,
    K_OTHER = 23,
};

static int nodeKind(cmark_node *n) {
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

class OutBuf {
public:
    std::vector<uint8_t> data;

    void put32(int32_t v) {
        const auto *p = reinterpret_cast<const uint8_t *>(&v);
        data.insert(data.end(), p, p + 4);
    }

    void putStr(const char *s, int len) {
        if (!s) {
            put32(-1);
            return;
        }
        int n = len >= 0 ? len : static_cast<int>(strlen(s));
        put32(n);
        if (n > 0) {
            const auto *p = reinterpret_cast<const uint8_t *>(s);
            data.insert(data.end(), p, p + n);
        }
    }
};

static void serializeNode(OutBuf &b, cmark_node *n) {
    int k = nodeKind(n);
    int a = 0;
    int c = 0;
    const char *lit = cmark_node_get_literal(n);
    const char *extra = nullptr;
    int extraLen = -1;

    switch (k) {
    case K_HEADING:
        a = cmark_node_get_heading_level(n);
        break;
    case K_LIST:
        a = cmark_node_get_list_type(n) == CMARK_ORDERED_LIST ? 1 : 0;
        c = cmark_node_get_list_start(n);
        break;
    case K_ITEM:
        a = strcmp(cmark_node_get_type_string(n), "tasklist")
                ? -1
                : (cmark_gfm_extensions_get_tasklist_item_checked(n) ? 1 : 0);
        break;
    case K_CODE_BLOCK:
        extra = cmark_node_get_fence_info(n);
        break;
    case K_LINK:
    case K_IMAGE:
        extra = cmark_node_get_url(n);
        break;
    case K_TABLE:
        a = cmark_gfm_extensions_get_table_columns(n);
        extra = reinterpret_cast<const char *>(cmark_gfm_extensions_get_table_alignments(n));
        extraLen = extra ? a : -1;
        break;
    default:
        break;
    }

    b.put32(k);
    b.put32(a);
    b.put32(c);
    b.putStr(lit, -1);
    b.putStr(extra, extraLen);

    int kids = 0;
    for (cmark_node *x = cmark_node_first_child(n); x; x = cmark_node_next(x)) {
        kids++;
    }
    b.put32(kids);
    for (cmark_node *x = cmark_node_first_child(n); x; x = cmark_node_next(x)) {
        serializeNode(b, x);
    }
}

static napi_value MarkdownParse(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);

    static std::once_flag regOnce;
    std::call_once(regOnce, []() { cmark_gfm_core_extensions_ensure_registered(); });

    void *srcData = nullptr;
    size_t srcLen = 0;
    napi_get_typedarray_info(env, argv[0], nullptr, &srcLen, &srcData, nullptr, nullptr);

    cmark_parser *ps = cmark_parser_new(CMARK_OPT_TABLE_SPANS | CMARK_OPT_SMART);
    const char *exts[] = {"table", "strikethrough", "tasklist"};
    for (const char *extName : exts) {
        cmark_syntax_extension *ext = cmark_find_syntax_extension(extName);
        if (ext) cmark_parser_attach_syntax_extension(ps, ext);
    }
    if (srcData && srcLen > 0) {
        cmark_parser_feed(ps, static_cast<const char *>(srcData), srcLen);
    }
    cmark_node *doc = cmark_parser_finish(ps);
    cmark_parser_free(ps);

    OutBuf out;
    out.data.reserve(srcLen * 3 + 64);
    if (doc) {
        serializeNode(out, doc);
        cmark_node_free(doc);
    }

    void *abData = nullptr;
    napi_value ab = nullptr;
    napi_create_arraybuffer(env, out.data.size(), &abData, &ab);
    if (!out.data.empty() && abData) {
        memcpy(abData, out.data.data(), out.data.size());
    }
    return ab;
}

} // namespace

void RegisterMarkdownNapi(napi_env env, napi_value exports) {
    NapiExportFn(env, exports, "markdownParse", MarkdownParse);
}
