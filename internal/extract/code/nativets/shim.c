//go:build nativets

// internal/grammar/assets/shim.c without its global buffer, so many threads can
// parse at once. Same records, same error codes.
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <tree_sitter/api.h>

#include "co_mem.h"

// wasm's char is signed, arm64 Linux's is not: the scanners must agree.
_Static_assert((char)-1 < 0, "build with CGO_CFLAGS=-fsigned-char");

extern const TSLanguage *co_lang_by_id(int id);

uint32_t co_symbol_count(int lang) {
  const TSLanguage *L = co_lang_by_id(lang);
  return L ? ts_language_symbol_count(L) : 0;
}

const char *co_symbol_name(int lang, uint32_t i) {
  return ts_language_symbol_name(co_lang_by_id(lang), (TSSymbol)i);
}

// co_init sends tree-sitter's allocations to the counting allocator. Once,
// before the first parse.
void co_init(void) { ts_set_allocator(co_malloc, co_calloc, co_realloc, co_free); }

enum { CO_OK = 0, CO_NO_LANGUAGE = -1, CO_NO_PARSE = -2, CO_OVER_LIMIT = -4 };

// Everything parse_records allocates is the parse's: after a jump out of any
// line of it, co_mem_end frees it all.
static __attribute__((noinline)) int parse_records(const TSLanguage *L, const char *src, uint32_t len, uint32_t **out, uint32_t *count) {
  TSParser *p = ts_parser_new();
  ts_parser_set_language(p, L);
  TSTree *tree = ts_parser_parse_string(p, NULL, src, len);
  if (!tree) {
    ts_parser_delete(p);
    return CO_NO_PARSE;
  }
  uint32_t *b = NULL, n = 0, cap = 0, depth = 0;
  TSTreeCursor cur = ts_tree_cursor_new(ts_tree_root_node(tree));
  for (;;) {
    TSNode node = ts_tree_cursor_current_node(&cur);
    if (n == cap) {
      cap = cap * 2 + 256;
      b = co_realloc(b, (size_t)cap * 6 * sizeof *b);
    }
    uint32_t *r = b + (size_t)n * 6;
    r[0] = ts_node_symbol(node);
    r[1] = ts_node_start_byte(node);
    r[2] = ts_node_end_byte(node);
    r[3] = ts_node_start_point(node).row;
    r[4] = ts_node_end_point(node).row;
    r[5] = (depth << 1) | (ts_node_is_named(node) ? 1u : 0u);
    n++;
    if (ts_tree_cursor_goto_first_child(&cur)) {
      depth++;
      continue;
    }
    for (;;) {
      if (ts_tree_cursor_goto_next_sibling(&cur)) break;
      if (!ts_tree_cursor_goto_parent(&cur)) goto done;
      depth--;
    }
  }
done:
  ts_tree_cursor_delete(&cur);
  ts_tree_delete(tree);
  ts_parser_delete(p);
  *out = b;
  *count = n;
  return CO_OK;
}

// co_parse returns 0 and count*6 u32 to hand to co_release, or a code. It holds
// at most limit bytes, and grows past big only one parse at a time. peak is the
// most it held.
int co_parse(int lang, const char *src, uint32_t len, size_t limit, size_t big, uint32_t **out, uint32_t *count, size_t *peak) {
  const TSLanguage *L = co_lang_by_id(lang);
  if (!L) return CO_NO_LANGUAGE;
  jmp_buf jump;
  int rc;
  co_mem_begin(limit, big, &jump);
  if (co_setjmp(jump) == 0) {
    rc = parse_records(L, src, len, out, count);
  } else {
    rc = CO_OVER_LIMIT; // no local of this frame is read after the jump
  }
  *peak = co_mem_end(rc == CO_OK ? *out : NULL);
  return rc;
}
