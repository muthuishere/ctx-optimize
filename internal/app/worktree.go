package app

// Worktree-aware store identity (openspec/changes/2026-11-29-worktree-aware-store,
// decisions A1, A1b, A2). A linked git worktree gets its own store key,
// <rootKey>--wt-<id>, where rootKey is what the MAIN checkout resolves to and id
// is git's own worktree id. The main checkout, submodules, clones and non-git
// directories keep the keys they always had.

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/gitwt"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// wtSeparator joins a repo's root key and a linked worktree's id.
const wtSeparator = "--wt-"

func wtSuffix(in gitwt.Info) string { return wtSeparator + store.SanitizeKey(in.ID) }

// mainCheckoutName is what the main checkout of in's repository resolves to
// for the same directory dir lies at inside the worktree: the pinned config
// name there, else that directory's basename. Mapping dir (not just the repo
// root) keeps two configs in one worktree (backend/ and frontend/, no root
// config) on two different keys, exactly as they are in the main checkout. A
// bare repository has no main checkout, so the worktree's own pinned name
// (cfgName) wins; else the bare directory's name without ".git" at the top,
// the directory's basename below it.
func mainCheckoutName(in gitwt.Info, dir, cfgName string) string {
	rel, err := filepath.Rel(in.Top, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		rel = "."
	}
	if in.MainRoot != "" {
		mdir := filepath.Join(in.MainRoot, rel)
		if pc, err := project.Load(mdir); err == nil {
			if k := store.SanitizeKey(pc.Name); k != "" {
				return k
			}
		}
		return store.SanitizeKey(filepath.Base(mdir))
	}
	if k := store.SanitizeKey(cfgName); k != "" {
		return k
	}
	if rel == "." {
		return store.SanitizeKey(in.RootName)
	}
	return store.SanitizeKey(filepath.Base(dir))
}

// identityKey is the root store key for the checkout directory dir, given the
// "name" of the config found there ("" when none): the pinned name, else the
// directory basename, and inside a linked worktree the main checkout's name
// for that directory plus the worktree suffix.
func identityKey(dir, cfgName string) (string, error) {
	in := gitwt.Find(dir)
	if in.Linked {
		if base := mainCheckoutName(in, dir, cfgName); base != "" {
			return base + wtSuffix(in), nil
		}
	}
	if k := store.SanitizeKey(cfgName); k != "" {
		return k, nil
	}
	return store.ModuleKey(dir)
}

// moduleOfKey is the root key a module_of child config names, re-keyed when
// the root it belongs to is a linked worktree.
func moduleOfKey(rootDir, moduleOf string) string {
	k := store.SanitizeKey(moduleOf)
	if in := gitwt.Find(rootDir); in.Linked {
		return k + wtSuffix(in)
	}
	return k
}

// defaultName is the name init writes into a NEW config: the directory
// basename, but a linked worktree names the repo (its main checkout), never
// its own throwaway directory. The worktree suffix is a key, not a name; it
// must not be committed.
func defaultName(dir string) (string, error) {
	if in := gitwt.Find(dir); in.Linked {
		if k := mainCheckoutName(in, dir, ""); k != "" {
			return k, nil
		}
	}
	return store.ModuleKey(dir)
}

// scopeBoundary reports whether the upward config walk must stop after
// looking in dir: the top of a linked worktree. A worktree nested inside its
// main checkout must never inherit the main checkout's config (and so its key).
func scopeBoundary(dir string) bool { return gitwt.IsLinkedTop(dir) }

// samePathOrWithin reports whether p is dir or lies inside it, comparing real
// paths so a symlinked temp dir does not make a checkout look foreign.
func samePathOrWithin(p, dir string) bool {
	rp, rd := realPath(p), realPath(dir)
	if rp == rd {
		return true
	}
	rel, err := filepath.Rel(rd, rp)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// forCheckout splits recorded sources into those that belong to the checkout a
// verb runs from and those recorded from anywhere else (ADR 2026-11-29 A2): a
// worktree that shared a key through an old store, a copied directory with a
// pinned name, a moved repo, a store pulled from a teammate. A source says
// nothing about THIS tree unless it lies in it.
func forCheckout(srcs []freshness.Source, checkout string) (own, foreign []freshness.Source) {
	if checkout == "" {
		return srcs, nil
	}
	for _, s := range srcs {
		if samePathOrWithin(s.Path, checkout) {
			own = append(own, s)
		} else {
			foreign = append(foreign, s)
		}
	}
	return own, foreign
}

// sourceCoversBase reports whether a recorded source path belongs to a gather
// of base: the same tree, or one inside the other (a module under its root).
func sourceCoversBase(srcPath, base string) bool {
	return samePathOrWithin(srcPath, base) || samePathOrWithin(base, srcPath)
}

// storeExists reports whether a store directory is already on disk; read verbs
// use it so they never create one.
func storeExists(root, key string) bool {
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(key)))
	return err == nil && fi.IsDir()
}
