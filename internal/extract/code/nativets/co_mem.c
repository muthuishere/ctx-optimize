//go:build nativets

// The parse memory ceiling (ADR 2027-01-02-native-parsers). tree-sitter never
// checks an allocation for NULL and its own allocator aborts the program, so a
// parse over its limit is not told "no memory": it is abandoned by a jump back
// to co_parse, and every block it holds is freed from the list kept here.
// No Go frame is ever jumped over.
#include "co_mem.h"

#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
static SRWLOCK turn = SRWLOCK_INIT;
#define turn_take() AcquireSRWLockExclusive(&turn)
#define turn_give() ReleaseSRWLockExclusive(&turn)
#define turn_try() TryAcquireSRWLockExclusive(&turn)
#else
#include <pthread.h>
static pthread_mutex_t turn = PTHREAD_MUTEX_INITIALIZER;
#define turn_take() pthread_mutex_lock(&turn)
#define turn_give() pthread_mutex_unlock(&turn)
#define turn_try() (pthread_mutex_trylock(&turn) == 0)
#endif

typedef struct Block {
  struct Block *prev, *next;
  size_t size; // with the header
} Block;

// The header, rounded up so the caller's memory stays aligned for anything.
#define HEAD ((sizeof(Block) + 15) & ~(size_t)15)

static _Thread_local struct {
  Block blocks; // ring of the parse's live blocks
  size_t used, peak, limit, big;
  uint64_t asked; // allocations, for fail_at
  int holds_turn;
  jmp_buf *jump;
} parse;

static atomic_llong live; // blocks of all parses, for the leak tests
static atomic_llong fail_at;

static void abandon(void) { co_longjmp(*parse.jump); }

// admit counts add more bytes, of which drop are given back once they are
// copied over, or abandons the parse.
static void admit(size_t add, size_t drop) {
  if ((long long)++parse.asked == atomic_load_explicit(&fail_at, memory_order_relaxed)) abandon();
  if (add > parse.limit - parse.used) abandon();
  if (!parse.holds_turn && parse.used - drop + add > parse.big) {
    // Nothing is waited for while the turn is held, so a holder always
    // finishes, and a waiter holds no more than big.
    turn_take();
    parse.holds_turn = 1;
  }
}

static void count(size_t add, size_t drop) {
  if (parse.used + add > parse.peak) parse.peak = parse.used + add;
  parse.used += add - drop;
}

static void link_block(Block *b) {
  b->next = parse.blocks.next;
  b->prev = &parse.blocks;
  b->next->prev = b;
  b->prev->next = b;
}

static void unlink_block(Block *b) {
  b->next->prev = b->prev;
  b->prev->next = b->next;
}

static void *take(size_t n, int zero) {
  if (n > parse.limit) abandon(); // so n + HEAD cannot overflow
  admit(n + HEAD, 0);
  Block *b = zero ? calloc(1, n + HEAD) : malloc(n + HEAD);
  if (!b) abandon();
  b->size = n + HEAD;
  count(b->size, 0);
  link_block(b);
  atomic_fetch_add_explicit(&live, 1, memory_order_relaxed);
  return (char *)b + HEAD;
}

void *co_malloc(size_t n) { return take(n, 0); }

void *co_calloc(size_t n, size_t size) {
  if (size && n > parse.limit / size) abandon();
  return take(n * size, 1);
}

void co_free(void *p) {
  if (!p) return;
  Block *b = (Block *)((char *)p - HEAD);
  unlink_block(b);
  parse.used -= b->size;
  atomic_fetch_sub_explicit(&live, 1, memory_order_relaxed);
  free(b);
}

void *co_realloc(void *p, size_t n) {
  if (!p) return co_malloc(n);
  Block *b = (Block *)((char *)p - HEAD);
  size_t old = b->size;
  if (n > parse.limit) abandon();
  // Growing holds the old and the new block until the bytes are copied.
  if (n + HEAD > old) admit(n + HEAD, old);
  Block *q = realloc(b, n + HEAD);
  if (!q) abandon(); // b is still listed, and is freed with the rest
  q->next->prev = q;
  q->prev->next = q;
  q->size = n + HEAD;
  count(q->size, old);
  return (char *)q + HEAD;
}

void co_mem_begin(size_t limit, size_t big, jmp_buf *jump) {
  parse.blocks.next = parse.blocks.prev = &parse.blocks;
  parse.used = parse.peak = 0;
  parse.asked = 0;
  parse.limit = limit;
  parse.big = big;
  parse.holds_turn = 0;
  parse.jump = jump;
}

size_t co_mem_end(void *keep) {
  Block *kept = keep ? (Block *)((char *)keep - HEAD) : NULL;
  if (kept) unlink_block(kept);
  while (parse.blocks.next != &parse.blocks) co_free((char *)parse.blocks.next + HEAD);
  if (parse.holds_turn) {
    parse.holds_turn = 0;
    turn_give();
  }
  parse.jump = NULL;
  return parse.peak;
}

void co_release(void *keep) {
  if (!keep) return;
  atomic_fetch_sub_explicit(&live, 1, memory_order_relaxed);
  free((char *)keep - HEAD);
}

// For the tests: the blocks not yet freed, whether the turn is free, and a
// forced abandon at the nth allocation of every parse (0 = off).
long long co_live_blocks(void) { return atomic_load(&live); }

int co_turn_free(void) {
  if (!turn_try()) return 0;
  turn_give();
  return 1;
}

void co_hold_turn(void) { turn_take(); }
void co_drop_turn(void) { turn_give(); }

void co_fail_at(long long n) { atomic_store(&fail_at, n); }
