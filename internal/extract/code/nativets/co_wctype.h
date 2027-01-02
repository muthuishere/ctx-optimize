// The C scanners ask the C library what is a space or a letter, and macOS,
// glibc, musl and Windows disagree outside ASCII. The wasm bundle has musl's
// answers, so the native build compiles them in and asks those on every system.
#include <assert.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <wchar.h>
#include <wctype.h>

int co_iswspace(int32_t c);
int co_iswalpha(int32_t c);
int co_iswalnum(int32_t c);
int co_iswdigit(int32_t c);

#undef iswspace
#undef iswalpha
#undef iswalnum
#undef iswdigit
#define iswspace co_iswspace
#define iswalpha co_iswalpha
#define iswalnum co_iswalnum
#define iswdigit co_iswdigit

// wasm's wchar_t is 32 bits and Windows' is 16; the C++ scanner keeps raw
// string delimiters in one.
#define wchar_t int32_t
