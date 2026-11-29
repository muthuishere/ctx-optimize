package app

// Worktree-aware stores: the regression matrix (fixtures).
//
// Six codebase shapes, built from generators so every file has real
// declarations and calls. Each fixture has three commits (c1 = tree +
// scaffold, then two more that touch the SAME pairs of files, so the
// git-history lane has >= 3 shared commits and emits co_changed_with edges),
// one uncommitted edit, and one untracked file the root .gitignore hides.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// wtmGoldenFiles loads a committed golden repo (internal/golden/testdata/repos)
// as a fixture file map, so the cross-module pins (imports, boundaries,
// deplinks) run on the repos the golden suite already trusts.
func wtmGoldenFiles(name string) map[string]string {
	root := filepath.Join("..", "golden", "testdata", "repos", name)
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		panic(err)
	}
	return files
}

// wtmAppendAll returns a commit that appends one line to each named file of
// base, so the files change together (co_changed_with needs 3 shared commits).
func wtmAppendAll(base map[string]string, line string, paths ...string) map[string]string {
	out := map[string]string{}
	for _, p := range paths {
		out[p] = base[p] + line
	}
	return out
}

func genGo(pkg, prefix string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	for i := 0; i < n; i++ {
		if i == 0 {
			fmt.Fprintf(&b, "func %s0() {}\n\n", prefix)
			continue
		}
		fmt.Fprintf(&b, "func %s%d() { %s%d() }\n\n", prefix, i, prefix, i-1)
	}
	return b.String()
}

func genTS(prefix string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i == 0 {
			fmt.Fprintf(&b, "export function %s0(): number { return 0; }\n\n", prefix)
			continue
		}
		fmt.Fprintf(&b, "export function %s%d(): number { return %s%d() + 1; }\n\n", prefix, i, prefix, i-1)
	}
	return b.String()
}

func genPy(prefix string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i == 0 {
			fmt.Fprintf(&b, "def %s0():\n    return 0\n\n\n", prefix)
			continue
		}
		fmt.Fprintf(&b, "def %s%d():\n    return %s%d() + 1\n\n\n", prefix, i, prefix, i-1)
	}
	return b.String()
}

func genMD(title string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "## %s section %d\n\nBody of section %d.\n\n", title, i, i)
	}
	return b.String()
}

// wtmFixtures: (a) Go, (b) TypeScript, (c) Python, (d) 3-module monorepo in
// mixed languages with root code, (e) pinned config name, (f) markdown and
// manifests only.
func wtmFixtures() []*wtmFixture {
	return []*wtmFixture{
		{
			name: "go-single", dirName: "goapp",
			files: map[string]string{
				"go.mod":         "module example.com/goapp\n\ngo 1.22\n",
				"main.go":        genGo("main", "Main", 3),
				"store/store.go": genGo("store", "Store", 3),
				"util/util.go":   genGo("util", "Util", 3),
				"README.md":      "# goapp\n\nA small Go app.\n",
			},
			later: []map[string]string{
				{"main.go": genGo("main", "Main", 4), "store/store.go": genGo("store", "Store", 4)},
				{"main.go": genGo("main", "Main", 5), "store/store.go": genGo("store", "Store", 5)},
			},
			touched:  []string{"."},
			editFile: "util/util.go", editAppend: "\nfunc EditedProbe() { Util0() }\n", editModule: ".",
			ignoredFile: "tmpgen/gen.go", ignoredBody: "package tmpgen\n\nfunc Generated() {}\n", ignoreRule: "tmpgen/",
		},
		{
			name: "ts-single", dirName: "tsapp",
			files: map[string]string{
				"package.json":  "{\n  \"name\": \"tsapp\",\n  \"version\": \"1.0.0\"\n}\n",
				"tsconfig.json": "{\n  \"compilerOptions\": {\"strict\": true}\n}\n",
				"src/index.ts":  genTS("idx", 3),
				"src/server.ts": genTS("srv", 3),
				"src/util.ts":   genTS("utl", 3),
			},
			later: []map[string]string{
				{"src/index.ts": genTS("idx", 4), "src/server.ts": genTS("srv", 4)},
				{"src/index.ts": genTS("idx", 5), "src/server.ts": genTS("srv", 5)},
			},
			touched:  []string{"."},
			editFile: "src/util.ts", editAppend: "\nexport function editedProbe(): number { return utl0(); }\n", editModule: ".",
			ignoredFile: "tmpgen/gen.ts", ignoredBody: "export function generated(): number { return 1; }\n", ignoreRule: "tmpgen/",
		},
		{
			name: "py-single", dirName: "pyapp",
			files: map[string]string{
				"pyproject.toml":  "[project]\nname = \"pyapp\"\nversion = \"0.1.0\"\n",
				"app/__init__.py": "",
				"app/core.py":     genPy("core", 3),
				"app/store.py":    genPy("store", 3),
				"app/util.py":     genPy("util", 3),
				"README.md":       "# pyapp\n",
			},
			later: []map[string]string{
				{"app/core.py": genPy("core", 4), "app/store.py": genPy("store", 4)},
				{"app/core.py": genPy("core", 5), "app/store.py": genPy("store", 5)},
			},
			touched:  []string{"."},
			editFile: "app/util.py", editAppend: "\ndef edited_probe():\n    return util0()\n", editModule: ".",
			ignoredFile: "tmpgen/gen.py", ignoredBody: "def generated():\n    return 1\n", ignoreRule: "tmpgen/",
		},
		{
			name: "monorepo", dirName: "mono", scan: true,
			files: map[string]string{
				"README.md":         "# mono\n",
				"main.go":           genGo("main", "RootMain", 2),
				"svc/api/go.mod":    "module example.com/mono/api\n\ngo 1.22\n",
				"svc/api/api.go":    genGo("api", "Api", 3),
				"svc/api/util.go":   genGo("api", "ApiUtil", 3),
				"web/package.json":  "{\n  \"name\": \"web\",\n  \"version\": \"1.0.0\"\n}\n",
				"web/app.ts":        genTS("app", 3),
				"web/util.ts":       genTS("wutil", 3),
				"py/pyproject.toml": "[project]\nname = \"worker\"\nversion = \"0.1.0\"\n",
				"py/job.py":         genPy("job", 3),
				"py/helpers.py":     genPy("helper", 3),
			},
			later: []map[string]string{
				{"svc/api/api.go": genGo("api", "Api", 4), "svc/api/util.go": genGo("api", "ApiUtil", 4),
					"web/app.ts": genTS("app", 4), "web/util.ts": genTS("wutil", 4),
					// py changes in c2 and is put back in c3: its TREE at head equals c1's, its
					// HISTORY does not (3 shared commits -> a co_changed_with edge at head).
					"py/job.py": genPy("job", 4), "py/helpers.py": genPy("helper", 4)},
				{"svc/api/api.go": genGo("api", "Api", 5), "svc/api/util.go": genGo("api", "ApiUtil", 5),
					"web/app.ts": genTS("app", 5), "web/util.ts": genTS("wutil", 5),
					"py/job.py": genPy("job", 3), "py/helpers.py": genPy("helper", 3)},
			},
			modules:  []string{"py", "svc/api", "web"},
			touched:  []string{"svc/api", "web"},
			editFile: "svc/api/util.go", editAppend: "\nfunc EditedProbe() { ApiUtil0() }\n", editModule: "svc/api",
			ignoredFile: "web/tmpgen/gen.ts", ignoredBody: "export function generated(): number { return 1; }\n", ignoreRule: "tmpgen/",
		},
		{
			name: "pinned-name", dirName: "pinned-src", pinned: "pinned-key",
			files: map[string]string{
				"go.mod":     "module example.com/pinned\n\ngo 1.22\n",
				"main.go":    genGo("main", "PMain", 3),
				"lib/lib.go": genGo("lib", "PLib", 3),
				"lib/aux.go": genGo("lib", "PAux", 3),
			},
			later: []map[string]string{
				{"main.go": genGo("main", "PMain", 4), "lib/lib.go": genGo("lib", "PLib", 4)},
				{"main.go": genGo("main", "PMain", 5), "lib/lib.go": genGo("lib", "PLib", 5)},
			},
			touched:  []string{"."},
			editFile: "lib/aux.go", editAppend: "\nfunc EditedProbe() { PAux0() }\n", editModule: ".",
			ignoredFile: "tmpgen/gen.go", ignoredBody: "package tmpgen\n\nfunc Generated() {}\n", ignoreRule: "tmpgen/",
		},
		{
			name: "docs-manifests", dirName: "docsonly",
			files: map[string]string{
				"README.md":        "# docsonly\n\nOnly prose and manifests.\n",
				"docs/guide.md":    genMD("Guide", 3),
				"docs/api.md":      genMD("Api", 3),
				"docs/notes.md":    genMD("Notes", 2),
				"package.json":     "{\n  \"name\": \"docsonly\",\n  \"version\": \"1.0.0\"\n}\n",
				"requirements.txt": "requests==2.31.0\n",
				"go.mod":           "module example.com/docsonly\n\ngo 1.22\n",
			},
			later: []map[string]string{
				{"docs/guide.md": genMD("Guide", 4), "docs/api.md": genMD("Api", 4)},
				{"docs/guide.md": genMD("Guide", 5), "docs/api.md": genMD("Api", 5)},
			},
			touched:  []string{"."},
			editFile: "docs/notes.md", editAppend: "\n## Edited probe\n\nAdded after the commit.\n", editModule: ".",
			ignoredFile: "tmpgen/gen.md", ignoredBody: "# Generated\n\nHidden by gitignore.\n", ignoreRule: "tmpgen/",
		},
		wtmGoldenFixtureMultimod(),
		wtmGoldenFixtureBoundary(),
	}
}

// wtmGoldenFixtureMultimod: the golden multi-module repo, with its committed
// config (named modules, one multi-path module spanning src/ and tests/, three
// languages). A module's label and store dir are its path (Billing, being
// multi-path, its name). Billing re-gathers on every edit anywhere: its tree
// signature is taken over the whole root (regatherExtra).
func wtmGoldenFixtureMultimod() *wtmFixture {
	files := wtmGoldenFiles("multimod")
	c2 := map[string]string{}
	c3 := map[string]string{}
	for k, v := range wtmAppendAll(files, "\n// c2\n", "services/api/main.go", "web/ui/app.js") {
		c2[k] = v
	}
	for k, v := range wtmAppendAll(files, "\n# c2\n", "services/api/Makefile") {
		c2[k] = v
	}
	c2["web/ui/package.json"] = files["web/ui/package.json"] + "\n"
	for k, v := range wtmAppendAll(files, "\n// c2\n// c3\n", "services/api/main.go", "web/ui/app.js") {
		c3[k] = v
	}
	for k, v := range wtmAppendAll(files, "\n# c2\n# c3\n", "services/api/Makefile") {
		c3[k] = v
	}
	c3["web/ui/package.json"] = files["web/ui/package.json"] + "\n\n"
	return &wtmFixture{
		name: "golden-multimod", dirName: "multimod", pinned: "goldenmm",
		files: files, later: []map[string]string{c2, c3},
		modules:  []string{"Billing", "services/api", "web/ui"},
		touched:  []string{"services/api", "web/ui"},
		editFile: "services/api/main.go", editAppend: "\nfunc EditedProbe() { validateOrder() }\n",
		editModule: "services/api", regatherExtra: []string{"Billing"},
		ignoredFile: "web/ui/tmpgen/gen.js", ignoredBody: "function generated() {}\n", ignoreRule: "tmpgen/",
	}
}

// wtmGoldenFixtureBoundary: the golden boundary repo (Go, TypeScript and Python
// calling out over http, config and processes) with its machine-readable
// boundaries.json, so port nodes and boundary edges are compared too.
func wtmGoldenFixtureBoundary() *wtmFixture {
	files := wtmGoldenFiles("boundary")
	pair := []string{"web/app.ts", "web/client.ts"}
	return &wtmFixture{
		name: "golden-boundary", dirName: "boundary",
		files: files,
		later: []map[string]string{
			wtmAppendAll(files, "\n// c2\n", pair...),
			wtmAppendAll(files, "\n// c2\n// c3\n", pair...),
		},
		touched:  []string{"."},
		editFile: "api/main.go", editAppend: "\nfunc EditedProbe() {}\n", editModule: ".",
		ignoredFile: "web/tmpgen/gen.ts", ignoredBody: "export function generated(): number { return 1; }\n", ignoreRule: "tmpgen/",
	}
}
