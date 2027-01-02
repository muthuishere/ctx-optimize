//go:build nativets

// internal/grammar/assets/shim.c without its global buffer, so many threads can
// parse at once. Same records, same error codes.
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <tree_sitter/api.h>

extern const TSLanguage *co_lang_by_id(int id);

uint32_t co_symbol_count(int lang) {
  const TSLanguage *L = co_lang_by_id(lang);
  return L ? ts_language_symbol_count(L) : 0;
}

const char *co_symbol_name(int lang, uint32_t i) {
  return ts_language_symbol_name(co_lang_by_id(lang), (TSSymbol)i);
}

// co_parse returns 0 and a malloc'd array of count*6 u32, or the shim's code.
int co_parse(int lang, const char *src, uint32_t len, uint32_t **out, uint32_t *count) {
  const TSLanguage *L = co_lang_by_id(lang);
  if (!L) return -1;
  TSParser *p = ts_parser_new();
  if (!p) return -2;
  ts_parser_set_language(p, L);
  TSTree *tree = ts_parser_parse_string(p, NULL, src, len);
  if (!tree) {
    ts_parser_delete(p);
    return -2;
  }
  uint32_t *b = NULL, n = 0, cap = 0, depth = 0;
  int rc = 0;
  TSTreeCursor cur = ts_tree_cursor_new(ts_tree_root_node(tree));
  for (;;) {
    TSNode node = ts_tree_cursor_current_node(&cur);
    if (n == cap) {
      cap = cap * 2 + 256;
      uint32_t *nb = realloc(b, (size_t)cap * 6 * sizeof *b);
      if (!nb) {
        rc = -3;
        goto done;
      }
      b = nb;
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
  if (rc) {
    free(b);
    return rc;
  }
  *out = b;
  *count = n;
  return 0;
}

// An optional allocator, to test one idea about the static musl build: each
// thread keeps freed blocks of up to 64 KB by size class and reuses them, so
// most calls never reach the C library's locks. Blocks are never given back.
#define CLASSES 12
typedef union Head {
  struct {
    size_t cls, size;
  } h;
  union Head *next;
  max_align_t align;
} Head;
static _Thread_local Head *spare[CLASSES];

static size_t class_of(size_t n) {
  size_t c = 0;
  while (c < CLASSES && ((size_t)32 << c) < n) c++;
  return c;
}
static void *cache_malloc(size_t n) {
  size_t c = class_of(n);
  Head *h = NULL;
  if (c < CLASSES && spare[c]) {
    h = spare[c];
    spare[c] = h->next;
  } else {
    h = malloc(sizeof(Head) + (c < CLASSES ? (size_t)32 << c : n));
    if (!h) abort();
  }
  h->h.cls = c;
  h->h.size = c < CLASSES ? (size_t)32 << c : n;
  return h + 1;
}
static void cache_free(void *p) {
  if (!p) return;
  Head *h = (Head *)p - 1;
  size_t c = h->h.cls;
  if (c < CLASSES) {
    h->next = spare[c];
    spare[c] = h;
  } else {
    free(h);
  }
}
static void *cache_calloc(size_t n, size_t size) {
  void *p = cache_malloc(n * size);
  memset(p, 0, n * size);
  return p;
}
static void *cache_realloc(void *p, size_t n) {
  if (!p) return cache_malloc(n);
  Head *h = (Head *)p - 1;
  if (n <= h->h.size) return p;
  void *q = cache_malloc(n);
  memcpy(q, p, h->h.size);
  cache_free(p);
  return q;
}
void co_use_cache(void) { ts_set_allocator(cache_malloc, cache_calloc, cache_realloc, cache_free); }
