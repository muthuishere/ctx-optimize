// blood.go — package.blood / workspace.blood recognizer (ADR
// 2027-01-01-blood-embedded-language): the package's own name and its
// `Dep { name: "..." }` entries, read literally.
package manifests

import "regexp"

const bloodNS = "blood"

var (
	bloodComment = regexp.MustCompile(`(?m)^\s*//.*$`)
	bloodPackage = regexp.MustCompile(`\bPackage\s*\{\s*name:\s*"([^"]+)"`)
	bloodDep     = regexp.MustCompile(`\bDep\s*\{([^{}]*)\}`)
	bloodName    = regexp.MustCompile(`\bname:\s*"([^"]+)"`)
	bloodVersion = regexp.MustCompile(`\bversion:\s*"([^"]+)"`)
)

func extractBlood(c *collector, rel, content string) {
	content = bloodComment.ReplaceAllString(content, "")
	if m := bloodPackage.FindStringSubmatch(content); m != nil {
		c.publishes(bloodNS, m[1], rel)
	}
	for _, dep := range bloodDep.FindAllStringSubmatch(content, -1) {
		name := bloodName.FindStringSubmatch(dep[1])
		if name == nil {
			continue
		}
		version := ""
		if v := bloodVersion.FindStringSubmatch(dep[1]); v != nil {
			version = v[1]
		}
		c.declares(rel, c.depNode(bloodNS, name[1]), version, "dependencies")
	}
}
