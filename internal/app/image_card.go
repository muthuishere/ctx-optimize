package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/imgcard"
	"github.com/muthuishere/ctx-optimize/internal/imgocr"
)

var errOCRUnavailable = errors.New("no OCR engine available")

func (c imageCfg) ocrConfig() imgocr.Config {
	return imgocr.Config{Engine: c.engine, Command: c.command, Format: c.format, TimeoutMS: c.timeoutMS}
}

// buildCard resolves the engine and makes the card for path (ADR 56). Every
// error is a reason to fall back to shrink; the caller never blocks the read.
func buildCard(root, path, cwd, host string, c imageCfg) (imgcard.Card, error) {
	eng, err := c.ocrConfig().Resolve()
	if err != nil {
		return imgcard.Card{}, fmt.Errorf("%w: %v", errOCRUnavailable, err)
	}
	variants, err := imgcard.ParsePercents(c.variants)
	if err != nil {
		return imgcard.Card{}, &imgcard.Error{Reason: "card-settings", Err: err}
	}
	gray, err := imgcard.ParsePercents(c.gray)
	if err != nil {
		return imgcard.Card{}, &imgcard.Error{Reason: "card-settings", Err: err}
	}
	return imgcard.Build(imgcard.Params{Root: root, Src: path, ProjectDir: projectDirOf(cwd), Host: host, Engine: eng,
		EngineSig: fmt.Sprint(c.engine, "|", c.command, "|", c.format),
		Edge:      c.edge, Floor: c.floor, Variants: variants, Gray: gray, KeepDays: c.keep})
}

// projectDirOf is the nearest directory at or above dir that holds .ctxoptimize/.
func projectDirOf(dir string) string {
	if dir == "" {
		dir, _ = os.Getwd()
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		if st, err := os.Stat(filepath.Join(dir, ".ctxoptimize")); err == nil && st.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
