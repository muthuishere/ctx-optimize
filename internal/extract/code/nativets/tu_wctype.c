//go:build nativets

// The four functions, from musl src/ctype (MIT License, Copyright (c) 2005-2020
// Rich Felker, et al.), taking a code point of any width.
#include <stdint.h>

static const unsigned char table[] = {
#include "musl_alpha.h"
};

int co_iswalpha(int32_t c) {
  uint32_t wc = (uint32_t)c;
  if (wc < 0x20000U) return (table[table[wc >> 8] * 32 + ((wc & 255) >> 3)] >> (wc & 7)) & 1;
  return wc < 0x2fffeU;
}

int co_iswdigit(int32_t c) { return (uint32_t)c - '0' < 10; }

int co_iswalnum(int32_t c) { return co_iswdigit(c) || co_iswalpha(c); }

int co_iswspace(int32_t c) {
  static const int32_t spaces[] = {' ',    '\t',   '\n',   '\r',   11,     12,     0x0085, 0x2000,
                                   0x2001, 0x2002, 0x2003, 0x2004, 0x2005, 0x2006, 0x2008, 0x2009,
                                   0x200a, 0x2028, 0x2029, 0x205f, 0x3000, 0};
  for (int i = 0; spaces[i]; i++)
    if (spaces[i] == c) return 1;
  return 0;
}
