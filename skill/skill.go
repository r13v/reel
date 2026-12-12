package skill

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed SKILL.md
var Markdown string

//go:embed references/*.md
var references embed.FS

// Reference returns the reference file at path, such as "references/voices.md", that SKILL.md points to.
func Reference(path string) (string, error) {
	b, err := fs.ReadFile(references, path)
	if err != nil {
		return "", fmt.Errorf("unknown skill reference %q; references: %s", path, strings.Join(ReferenceNames(), ", "))
	}
	return string(b), nil
}

// ReferenceNames returns the paths of the reference files in sorted order.
func ReferenceNames() []string {
	entries, err := references.ReadDir("references")
	if err != nil {
		panic(err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = "references/" + e.Name()
	}
	return names
}
