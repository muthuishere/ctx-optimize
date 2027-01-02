//go:build nativets && cgo

package nativets

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// A scanner or parser that asks the C library for memory escapes the parse
// ceiling, and its blocks leak when a parse is abandoned. So no compiled unit
// of a grammar may refer to the C library's allocator.
func TestGrammarsNeverCallTheCAllocator(t *testing.T) {
	cc, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	units, err := filepath.Glob("tu_*.c")
	if err != nil {
		t.Fatal(err)
	}
	scanners := 0
	for _, u := range units {
		if u == "tu_runtime_lib.c" { // tree-sitter's default allocator, replaced at start
			continue
		}
		if strings.HasSuffix(u, "_scanner.c") {
			scanners++
		}
		obj := filepath.Join(t.TempDir(), "u.o")
		args := append(strings.Fields(string(cc)), "-std=c11", "-D_DEFAULT_SOURCE", "-D_DARWIN_C_SOURCE", "-O2", "-fsigned-char", "-fno-builtin", "-Dnativets",
			"-I_src", "-I_src/tree-sitter/lib/include", "-I_src/tree-sitter/lib/src", "-I_src/tree-sitter-typescript/typescript/src", "-c", u, "-o", obj)
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", u, err, out)
		}
		var bad []string
		for _, s := range undefined(t, obj) {
			s = strings.TrimPrefix(strings.TrimPrefix(s, "__imp_"), "_")
			if slices.Contains([]string{"malloc", "calloc", "realloc", "free", "strdup", "strndup", "aligned_alloc"}, s) {
				bad = append(bad, s)
			}
		}
		if bad != nil {
			t.Errorf("%s calls the C library's allocator: %v", u, bad)
		}
	}
	if scanners == 0 {
		t.Fatal("no scanner units checked")
	}
}

func undefined(t *testing.T, obj string) (names []string) {
	switch runtime.GOOS {
	case "darwin":
		f, err := macho.Open(obj)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for _, s := range f.Symtab.Syms {
			if s.Type&0x0e == 0 { // N_UNDF
				names = append(names, s.Name)
			}
		}
	case "windows":
		f, err := pe.Open(obj)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for _, s := range f.Symbols {
			if s.SectionNumber == 0 {
				names = append(names, s.Name)
			}
		}
	default:
		f, err := elf.Open(obj)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		syms, err := f.Symbols()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range syms {
			if s.Section == elf.SHN_UNDEF {
				names = append(names, s.Name)
			}
		}
	}
	return names
}
