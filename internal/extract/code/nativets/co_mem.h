// The allocator every byte of one parse goes through (co_mem.c).
#include <setjmp.h>
#include <stddef.h>
#include <stdint.h>

// A jump from the allocator back to co_parse. On Windows longjmp unwinds the
// stack through SEH unless setjmp was given no frame, and unwinding fails on
// frames compiled without unwind tables; nothing here needs unwinding.
#ifdef _WIN32
#define co_setjmp(env) _setjmp((env), NULL)
#define co_longjmp(env) longjmp((env), 1)
#else
#define co_setjmp(env) _setjmp(env)
#define co_longjmp(env) _longjmp((env), 1)
#endif

void *co_malloc(size_t n);
void *co_calloc(size_t n, size_t size);
void *co_realloc(void *p, size_t n);
void co_free(void *p);

// co_mem_begin starts this thread's parse: at most limit bytes, and past big
// bytes only while holding the process's one turn. A parse that may not have
// what it asks for jumps to *jump.
void co_mem_begin(size_t limit, size_t big, jmp_buf *jump);
// co_mem_end frees every block of the parse except keep, gives the turn back
// and returns the most bytes the parse held.
size_t co_mem_end(void *keep);
// co_release frees the block co_mem_end kept. Any thread may call it.
void co_release(void *keep);
