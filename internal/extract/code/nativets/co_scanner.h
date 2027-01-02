// What every C scanner is built with. Included before the scanner's source.
#include "co_mem.h"
#include "co_wctype.h"

// A scanner's own memory counts towards the parse like tree-sitter's. Their
// ts_malloc family is the C library's unless renamed here; the system headers
// are already read (co_wctype.h).
#define malloc co_malloc
#define calloc co_calloc
#define realloc co_realloc
#define free co_free
