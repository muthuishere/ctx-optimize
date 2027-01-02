// The shipped shim (internal/grammar/assets/shim.c) without its global buffer: each
// call returns its own dump, so many threads can parse at once. The records are the same.
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <tree_sitter/api.h>

extern const TSLanguage *co_lang_by_id(int id);

typedef struct {
  size_t len, cap;
  uint8_t *b;
} Dump;

static int put(Dump *d, const uint32_t *v, size_t n) {
  size_t need = d->len + n * 4;
  if (need > d->cap) {
    size_t cap = need * 2 + 4096;
    uint8_t *nb = realloc(d->b, cap);
    if (!nb) return -1;
    d->b = nb;
    d->cap = cap;
  }
  memcpy(d->b + d->len, v, n * 4);
  d->len = need;
  return 0;
}

void spk_free(uint64_t h) {
  Dump *d = (Dump *)(uintptr_t)h;
  if (d) {
    free(d->b);
    free(d);
  }
}
uint64_t spk_len(uint64_t h) { return ((Dump *)(uintptr_t)h)->len; }
void spk_copy(uint64_t h, uint8_t *out, size_t n) { memcpy(out, ((Dump *)(uintptr_t)h)->b, n); }

// 0 = no such language or out of memory.
uint64_t spk_parse(uint32_t lang, const uint8_t *src, size_t len) {
  const TSLanguage *L = co_lang_by_id((int)lang);
  if (!L) return 0;
  TSParser *p = ts_parser_new();
  ts_parser_set_language(p, L);
  TSTree *tree = ts_parser_parse_string(p, NULL, (const char *)src, (uint32_t)len);
  Dump *d = calloc(1, sizeof(Dump));
  uint32_t count = 0, depth = 0;
  int bad = !tree || !d || put(d, &count, 1);
  if (!bad) {
    TSTreeCursor cur = ts_tree_cursor_new(ts_tree_root_node(tree));
    for (;;) {
      TSNode n = ts_tree_cursor_current_node(&cur);
      uint32_t r[6] = {ts_node_symbol(n), ts_node_start_byte(n), ts_node_end_byte(n),
                       ts_node_start_point(n).row, ts_node_end_point(n).row,
                       (depth << 1) | (ts_node_is_named(n) ? 1u : 0u)};
      if (put(d, r, 6)) {
        bad = 1;
        break;
      }
      count++;
      if (ts_tree_cursor_goto_first_child(&cur)) {
        depth++;
        continue;
      }
      int more = 1;
      while (!ts_tree_cursor_goto_next_sibling(&cur)) {
        if (!ts_tree_cursor_goto_parent(&cur)) {
          more = 0;
          break;
        }
        depth--;
      }
      if (!more) break;
    }
    ts_tree_cursor_delete(&cur);
    if (!bad) memcpy(d->b, &count, 4);
  }
  if (tree) ts_tree_delete(tree);
  ts_parser_delete(p);
  if (bad) {
    spk_free((uint64_t)(uintptr_t)d);
    return 0;
  }
  return (uint64_t)(uintptr_t)d;
}
