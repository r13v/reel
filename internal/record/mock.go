package record

import (
	"fmt"
	"os"

	"github.com/r13v/reel/internal/scene"
)

func checkMockFiles(sc *scene.Scene) error {
	for _, m := range sc.AllMocks() {
		if m.File == "" {
			continue
		}
		raw, err := os.ReadFile(m.File)
		if err != nil {
			return fmt.Errorf("mock.file: %w", err)
		}
		if _, err := m.Events(raw); err != nil {
			return fmt.Errorf("mock.file %s: %w", m.File, err)
		}
	}
	return nil
}
