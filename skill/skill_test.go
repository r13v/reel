package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/r13v/reel/internal/scene"
)

func extractYAMLBlocks(md string) ([]string, error) {
	var blocks []string
	var cur strings.Builder
	inYAML := false
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if !inYAML {
			if trimmed == "```yaml" {
				inYAML = true
				cur.Reset()
			}
			continue
		}
		if trimmed == "```" {
			blocks = append(blocks, cur.String())
			inYAML = false
			continue
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
	}
	if inYAML {
		return nil, fmt.Errorf("unclosed ```yaml fence in SKILL.md")
	}
	return blocks, nil
}

func loadSceneSnippet(t *testing.T, raw string) error {
	t.Helper()
	dir := t.TempDir()

	var header struct {
		Include []string `yaml:"include"`
	}
	_ = yaml.Unmarshal([]byte(raw), &header)
	for _, inc := range header.Include {
		p := filepath.Join(dir, inc)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte("setup:\n  - pause: 10ms\n"), 0o644); err != nil {
			return err
		}
	}

	scenePath := filepath.Join(dir, "scene.yaml")
	if err := os.WriteFile(scenePath, []byte(raw), 0o644); err != nil {
		return err
	}
	_, err := scene.Load(scenePath)
	return err
}

func TestSkillYAMLExamplesValidate(t *testing.T) {
	blocks, err := extractYAMLBlocks(Markdown)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) == 0 {
		t.Fatal("expected at least one fenced yaml block in SKILL.md")
	}
	for i, block := range blocks {
		if err := loadSceneSnippet(t, block); err != nil {
			t.Fatalf("SKILL.md yaml block %d failed scene.Load: %v", i+1, err)
		}
	}
}

func TestReferencesMatchPointers(t *testing.T) {
	pointed := map[string]bool{}
	for _, m := range regexp.MustCompile("`reel skill (references/[a-z-]+\\.md)`").FindAllStringSubmatch(Markdown, -1) {
		pointed[m[1]] = true
		if _, err := Reference(m[1]); err != nil {
			t.Errorf("SKILL.md points to %s: %v", m[1], err)
		}
	}
	for _, name := range ReferenceNames() {
		if !pointed[name] {
			t.Errorf("%s has no `reel skill %s` pointer in SKILL.md", name, name)
		}
	}
	if _, err := Reference("../SKILL.md"); err == nil {
		t.Error("Reference read a file outside references/")
	}
}
