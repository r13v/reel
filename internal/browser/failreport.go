package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// failProbeTimeout bounds each read of the page for the fail report, so a stalled
// tab does not hold the report back.
const failProbeTimeout = 3 * time.Second

// WriteFailReport writes screenshot.png and report.md about cause, the error of a
// scene step, to dir, and returns the path of report.md. The screenshot and the URL
// are skipped when the tab does not answer.
func (s *Session) WriteFailReport(dir string, cause error) (string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("create fail report dir: %w", err)
	}

	screenshot := "screenshot.png"
	shot, err := callWithin(s.ctx, failProbeTimeout, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format: page.CaptureScreenshotFormatPng,
	})
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, screenshot), shot.Data, 0o600)
	}
	if err != nil {
		screenshot = "skipped: " + err.Error()
	}
	pageURL, err := run(s.ctx, failProbeTimeout, "Runtime.evaluate", chromedp.Evaluate[string](`location.href`))
	if err != nil {
		pageURL = "unknown: " + err.Error()
	}
	console, exceptions, responses := s.watch.logs()

	var b strings.Builder
	fmt.Fprintf(&b, "# reel failure\n\n## Error\n\n```\n%s\n```\n\n", cause)
	fmt.Fprintf(&b, "- URL: %s\n- Screenshot: %s\n", pageURL, screenshot)
	writeLogSection(&b, "Console errors", console)
	writeLogSection(&b, "Uncaught exceptions", exceptions)
	writeLogSection(&b, "Failed responses (HTTP status 400 or higher)", responses)

	reportPath := filepath.Join(dir, "report.md")
	if err := os.WriteFile(reportPath, []byte(b.String()), 0o600); err != nil {
		return "", fmt.Errorf("write fail report: %w", err)
	}
	return reportPath, nil
}

func writeLogSection(b *strings.Builder, title string, entries []string) {
	fmt.Fprintf(b, "\n## %s (%d)\n\n", title, len(entries))
	if len(entries) == 0 {
		b.WriteString("None.\n")
		return
	}
	for _, e := range entries {
		fmt.Fprintf(b, "```\n%s\n```\n", e)
	}
}
