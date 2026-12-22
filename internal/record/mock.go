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
		info, err := os.Stat(m.File)
		if err != nil {
			return fmt.Errorf("mock.file: %w", err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("mock.file: %s is not a regular file", m.File)
		}
	}
	return nil
}
