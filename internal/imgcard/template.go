// Package imgcard builds the OCR card the image hook points a read at (ADR 56):
// the text of the image first, then a menu of pixel copies the model can read
// itself. The card is a template (an embedded default per host, overridable
// per machine and per repo), and it never names the original file's path, so
// a read of it cannot be redirected back to the card.
package imgcard

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed templates/*.md
var embedded embed.FS

// Placeholders are the only {{names}} a card template may use.
var Placeholders = []string{"path", "dims", "bytes", "engine", "ocr_text", "variants", "recommended"}

// FileName is the override file name, in the store root and in .ctxoptimize/.
const FileName = "image-card.md"

var placeholderRE = regexp.MustCompile("\\{\\{\\s*([A-Za-z0-9_]+)\\s*\\}\\}")

// Validate fails on an unknown or malformed placeholder. It runs at config
// time (setting image-mode ocr, ocr-check, image card), never in the hook.
func Validate(tpl string) error {
	allowed := map[string]bool{}
	for _, p := range Placeholders {
		allowed[p] = true
	}
	for _, m := range placeholderRE.FindAllStringSubmatch(tpl, -1) {
		if !allowed[m[1]] {
			return fmt.Errorf("image card template: unknown placeholder {{%s}} (allowed: %s)", m[1], placeholderList())
		}
	}
	if strings.Contains(placeholderRE.ReplaceAllString(tpl, ""), "{{") {
		return fmt.Errorf("image card template: malformed {{ }} (allowed placeholders: %s)", placeholderList())
	}
	return nil
}

func placeholderList() string {
	l := make([]string, len(Placeholders))
	for i, p := range Placeholders {
		l[i] = "{{" + p + "}}"
	}
	return strings.Join(l, " ")
}

// Template is a resolved card template and where it came from.
type Template struct {
	Text   string
	Source string // "project", "global" or "default (<host>)"
}

// Load resolves the template: the repo's .ctxoptimize/image-card.md, else the
// store root's image-card.md, else the embedded default for host (claude or
// devin; anything else gets claude's). An override that fails Validate is an
// error, never silently replaced.
func Load(storeRoot, projectDir, host string) (Template, error) {
	for _, c := range []struct{ path, source string }{
		{filepath.Join(projectDir, ".ctxoptimize", FileName), "project"},
		{filepath.Join(storeRoot, FileName), "global"},
	} {
		if projectDir == "" && c.source == "project" {
			continue
		}
		b, err := os.ReadFile(c.path)
		if err != nil {
			continue
		}
		if err := Validate(string(b)); err != nil {
			return Template{}, fmt.Errorf("%s (%s): %w", c.path, c.source, err)
		}
		return Template{Text: string(b), Source: c.source}, nil
	}
	if host != "devin" {
		host = "claude"
	}
	b, err := embedded.ReadFile("templates/card-" + host + ".md")
	if err != nil {
		return Template{}, err
	}
	return Template{Text: string(b), Source: "default (" + host + ")"}, nil
}

// Hosts lists the hosts with an embedded default.
func Hosts() []string {
	ents, _ := embedded.ReadDir("templates")
	var out []string
	for _, e := range ents {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(e.Name(), "card-"), ".md"))
	}
	sort.Strings(out)
	return out
}

// Render fills the placeholders. Values are inserted literally (a value that
// itself contains {{x}} is not expanded again).
func Render(tpl string, v map[string]string) string {
	return placeholderRE.ReplaceAllStringFunc(tpl, func(m string) string {
		return v[placeholderRE.FindStringSubmatch(m)[1]]
	})
}
