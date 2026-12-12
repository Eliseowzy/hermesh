// Prototype of what the Android JNI layer would do: parse with the same cmark-gfm
// (swift-cmark 0.9.0) and the same options and extensions swift-markdown uses, and print the tree.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "cmark-gfm.h"
#include "cmark-gfm-core-extensions.h"
static void esc(const char *s) { putchar('"'); for (; s && *s; s++) { unsigned char c = (unsigned char)*s; if (c == '"' || c == '\\') { putchar('\\'); putchar(c); } else if (c == '\n') fputs("\\n", stdout); else if (c == '\r') fputs("\\r", stdout); else if (c == '\t') fputs("\\t", stdout); else if (c < 0x20) printf("\\u%04x", c); else putchar(c); } putchar('"'); }
static void kids(cmark_node *n);
static void dump(cmark_node *n) {
  const char *t = cmark_node_get_type_string(n);
  if (!strcmp(t, "heading")) printf("heading[%d]", cmark_node_get_heading_level(n));
  else if (!strcmp(t, "list")) { if (cmark_node_get_list_type(n) == CMARK_ORDERED_LIST) printf("list[o,%d]", cmark_node_get_list_start(n)); else printf("list[b]"); }
  else if (!strcmp(t, "tasklist")) printf("tasklist[%d]", cmark_gfm_extensions_get_tasklist_item_checked(n) ? 1 : 0);
  else if (!strcmp(t, "code_block")) { const char *info = cmark_node_get_fence_info(n); char lang[128]; size_t i = 0; for (; info && info[i] && info[i] != ' ' && info[i] != '\t' && i < 127; i++) lang[i] = info[i]; lang[i] = 0; printf("code_block["); esc(lang); putchar(','); esc(cmark_node_get_literal(n)); putchar(']'); }
  else if (!strcmp(t, "html_block") || !strcmp(t, "html_inline") || !strcmp(t, "text") || !strcmp(t, "code")) { printf("%s[", t); esc(cmark_node_get_literal(n)); putchar(']'); }
  else if (!strcmp(t, "link") || !strcmp(t, "image")) { printf("%s[", t); esc(cmark_node_get_url(n)); putchar(']'); }
  else if (!strcmp(t, "table")) { int cols = cmark_gfm_extensions_get_table_columns(n); uint8_t *a = cmark_gfm_extensions_get_table_alignments(n); printf("table["); for (int i = 0; i < cols; i++) putchar(a[i] ? a[i] : '-'); putchar(']'); }
  else fputs(t, stdout);
  kids(n);
}
static void kids(cmark_node *n) { cmark_node *c = cmark_node_first_child(n); if (!c) return; putchar('('); for (int i = 0; c; c = cmark_node_next(c), i++) { if (i) putchar(','); dump(c); } putchar(')'); }
int main(int argc, char **argv) {
  cmark_gfm_core_extensions_ensure_registered();
  FILE *f = fopen(argv[1], "rb"); long n; char *buf = NULL; size_t cap = 0;
  while (fscanf(f, "LEN %ld\n", &n) == 1) {
    if ((size_t)n + 1 > cap) { cap = n + 1; buf = realloc(buf, cap); }
    if (fread(buf, 1, n, f) != (size_t)n) return 2; fgetc(f);
    const char *o = argc > 2 ? argv[2] : "smart,table,strikethrough,tasklist";
    cmark_parser *p = cmark_parser_new(CMARK_OPT_TABLE_SPANS | (strstr(o, "smart") ? CMARK_OPT_SMART : 0) | (strstr(o, "footnotes") ? CMARK_OPT_FOOTNOTES : 0));
    const char *exts[] = {"table", "strikethrough", "tasklist", "autolink"};
    for (int e = 0; e < 4; e++) if (strstr(o, exts[e])) cmark_parser_attach_syntax_extension(p, cmark_find_syntax_extension(exts[e]));
    cmark_parser_feed(p, buf, n); cmark_node *doc = cmark_parser_finish(p);
    dump(doc); putchar('\n'); cmark_node_free(doc); cmark_parser_free(p);
  }
  return 0;
}
