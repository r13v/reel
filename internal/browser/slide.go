package browser

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

type transparentRGBA struct {
	R int     `json:"r"`
	G int     `json:"g"`
	B int     `json:"b"`
	A float64 `json:"a"`
}

type setTransparentBGParams struct {
	Color transparentRGBA `json:"color"`
}

var setTransparentBG = cdp.Command[setTransparentBGParams, cdp.Empty]{
	Method: "Emulation.setDefaultBackgroundColorOverride",
}

// RenderCard renders a title, section, or end card to a 1920x1080 PNG using headless Chrome.
func (s *Session) RenderCard(ctx context.Context, card scene.Card, outPath string) error {
	var buf bytes.Buffer
	if err := cardTemplate.Execute(&buf, card); err != nil {
		return fmt.Errorf("render card HTML: %w", err)
	}
	return s.renderHTML(ctx, buf.String(), outPath, false)
}

type diffLine struct {
	Kind string // "ctx", "add", "del", "hunk"
	Text string
}

type diffView struct {
	Title string
	Path  string
	Base  string
	Head  string
	Lines []diffLine
}

// RenderDiff runs git diff for base..head on path (resolved from repo root) and renders a 1920x1080 PNG code slide.
func (s *Session) RenderDiff(ctx context.Context, repoDir string, diff scene.Diff, outPath string) error {
	rootCmd := exec.CommandContext(ctx, "git", "-C", repoDir, "rev-parse", "--show-toplevel")
	rootOut, err := rootCmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("resolve git repository root from %s: %w (%s)", repoDir, err, strings.TrimSpace(string(rootOut)))
	}
	repoRoot := strings.TrimSpace(string(rootOut))

	for _, ref := range []string{diff.Base, diff.Head} {
		cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "rev-parse", "--verify", ref+"^{commit}")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("invalid git commit ref %q: %w (%s)", ref, err, strings.TrimSpace(string(out)))
		}
	}

	baseExists := gitBlobExists(ctx, repoRoot, diff.Base, diff.Path)
	headExists := gitBlobExists(ctx, repoRoot, diff.Head, diff.Path)
	if !baseExists && !headExists {
		return fmt.Errorf("git path %q not found in either %s or %s", diff.Path, diff.Base, diff.Head)
	}

	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "diff", "--no-color", "--unified=4", diff.Base, diff.Head, "--", diff.Path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git diff %s..%s -- %s failed: %w (%s)", diff.Base, diff.Head, diff.Path, err, strings.TrimSpace(string(out)))
	}

	var lines []diffLine
	for _, raw := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if strings.HasPrefix(raw, "diff --git") || strings.HasPrefix(raw, "index ") ||
			strings.HasPrefix(raw, "--- ") || strings.HasPrefix(raw, "+++ ") {
			continue
		}
		kind := "ctx"
		switch {
		case strings.HasPrefix(raw, "@@"):
			kind = "hunk"
		case strings.HasPrefix(raw, "+"):
			kind = "add"
		case strings.HasPrefix(raw, "-"):
			kind = "del"
		}
		lines = append(lines, diffLine{Kind: kind, Text: raw})
		if len(lines) >= 34 {
			break
		}
	}
	if len(lines) == 0 {
		lines = []diffLine{{Kind: "ctx", Text: "(no differences between " + diff.Base + " and " + diff.Head + ")"}}
	}

	title := diff.Title
	if title == "" {
		title = diff.Path
	}

	var buf bytes.Buffer
	if err := diffTemplate.Execute(&buf, diffView{
		Title: title,
		Path:  diff.Path,
		Base:  diff.Base,
		Head:  diff.Head,
		Lines: lines,
	}); err != nil {
		return fmt.Errorf("render diff HTML: %w", err)
	}
	return s.renderHTML(ctx, buf.String(), outPath, false)
}

func gitBlobExists(ctx context.Context, repoRoot, ref, path string) bool {
	spec := fmt.Sprintf("%s:%s", ref, path)
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "cat-file", "-e", spec)
	return cmd.Run() == nil
}

type cameraOverlayView struct {
	DimStyle       template.CSS
	HighlightStyle template.CSS
}

// RenderCameraOverlay renders a transparent 1920x1080 RGBA PNG containing dim and/or highlight overlays.
func (s *Session) RenderCameraOverlay(ctx context.Context, dim, highlight *Rect, outPath string) error {
	rectCSS := func(r *Rect) template.CSS {
		if r == nil {
			return ""
		}
		//nolint:gosec // G203: CSS string contains only numeric viewport coordinates formatted in Go
		return template.CSS(fmt.Sprintf("left:%.1fpx;top:%.1fpx;width:%.1fpx;height:%.1fpx;", r.X, r.Y, r.W, r.H))
	}
	var buf bytes.Buffer
	if err := cameraOverlayTemplate.Execute(&buf, cameraOverlayView{
		DimStyle:       rectCSS(padRect(dim, 12)),
		HighlightStyle: rectCSS(padRect(highlight, 8)),
	}); err != nil {
		return fmt.Errorf("render camera overlay HTML: %w", err)
	}
	return s.renderHTML(ctx, buf.String(), outPath, true)
}

type calloutOverlayView struct {
	Text  string
	Style template.CSS
}

// RenderCalloutOverlay renders a transparent 1920x1080 RGBA PNG containing a positioned callout pill.
func (s *Session) RenderCalloutOverlay(ctx context.Context, callout scene.Callout, target *Rect, outPath string) error {
	//nolint:gosec // G203: CSS string contains only static positions and numeric coordinates formatted in Go
	style := template.CSS(computeCalloutPosition(target, callout.Position))
	var buf bytes.Buffer
	if err := calloutOverlayTemplate.Execute(&buf, calloutOverlayView{
		Text:  callout.Text,
		Style: style,
	}); err != nil {
		return fmt.Errorf("render callout overlay HTML: %w", err)
	}
	return s.renderHTML(ctx, buf.String(), outPath, true)
}

func padRect(r *Rect, pad float64) *Rect {
	if r == nil {
		return nil
	}
	x := max(0.0, r.X-pad)
	y := max(0.0, r.Y-pad)
	w := min(float64(ViewportWidth)-x, r.W+2*pad)
	h := min(float64(ViewportHeight)-y, r.H+2*pad)
	return &Rect{X: x, Y: y, W: w, H: h}
}

func computeCalloutPosition(target *Rect, pos string) string {
	if target == nil {
		switch pos {
		case "top":
			return "left: 50%; top: 56px; transform: translateX(-50%);"
		case "left":
			return "left: 56px; top: 50%; transform: translateY(-50%);"
		case "right":
			return "right: 56px; top: 50%; transform: translateY(-50%);"
		case "top-left":
			return "left: 56px; top: 56px;"
		case "top-right":
			return "right: 56px; top: 56px;"
		case "bottom-left":
			return "left: 56px; bottom: 56px;"
		case "bottom-right":
			return "right: 56px; bottom: 56px;"
		default:
			return "left: 50%; bottom: 56px; transform: translateX(-50%);"
		}
	}

	if pos == "" {
		if target.Y+target.H+110 < float64(ViewportHeight) {
			pos = "bottom"
		} else {
			pos = "top"
		}
	}
	cx, cy := target.Center()
	clampX := func(x float64) float64 { return min(max(x, 260), float64(ViewportWidth)-260) }
	clampY := func(y float64) float64 { return min(max(y, 64), float64(ViewportHeight)-110) }

	switch pos {
	case "top":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translate(-50%%, -100%%);", clampX(cx), max(72.0, target.Y-20))
	case "left":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translate(-100%%, -50%%);", max(420.0, target.X-24), clampY(cy))
	case "right":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateY(-50%%);", min(float64(ViewportWidth)-440, target.X+target.W+24), clampY(cy))
	case "top-left":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateY(-100%%);", min(max(target.X, 40), float64(ViewportWidth)-480), max(72.0, target.Y-20))
	case "top-right":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translate(-100%%, -100%%);", max(target.X+target.W, 480), max(72.0, target.Y-20))
	case "bottom-left":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx;", min(max(target.X, 40), float64(ViewportWidth)-480), min(target.Y+target.H+20, float64(ViewportHeight)-110))
	case "bottom-right":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateX(-100%%);", max(target.X+target.W, 480), min(target.Y+target.H+20, float64(ViewportHeight)-110))
	default: // bottom
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateX(-50%%);", clampX(cx), min(target.Y+target.H+20, float64(ViewportHeight)-110))
	}
}

func (s *Session) renderHTML(ctx context.Context, htmlContent, outPath string, transparent bool) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil {
		return fmt.Errorf("create slide output dir: %w", err)
	}

	parentCtx, releaseParent := s.bindContext(ctx)
	defer releaseParent()
	tabCtx, cancelTab := chromedp.NewContext(parentCtx)
	defer func() {
		_ = chromedp.Cancel(tabCtx)
		cancelTab()
	}()

	if err := chromedp.Do(tabCtx, chromedp.Navigate("about:blank")); err != nil {
		return fmt.Errorf("init slide tab: %w", err)
	}

	targetID := chromedp.FromContext(tabCtx).Target.TargetID
	win, err := chromedp.CallBrowser(tabCtx, cdpbrowser.GetWindowForTarget, cdpbrowser.GetWindowForTargetParams{
		TargetID: targetID,
	})
	if err != nil {
		return fmt.Errorf("get window for slide tab: %w", err)
	}
	if _, err := chromedp.CallBrowser(tabCtx, cdpbrowser.SetContentsSize, cdpbrowser.SetContentsSizeParams{
		WindowID: win.WindowID,
		Width:    ViewportWidth,
		Height:   ViewportHeight,
	}); err != nil {
		return fmt.Errorf("size slide tab: %w", err)
	}

	if transparent {
		if _, err := chromedp.Call(tabCtx, setTransparentBG, setTransparentBGParams{
			Color: transparentRGBA{R: 0, G: 0, B: 0, A: 0},
		}); err != nil {
			return fmt.Errorf("set transparent background: %w", err)
		}
	}

	ft, err := chromedp.Call(tabCtx, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return fmt.Errorf("get slide frame tree: %w", err)
	}
	if _, err := chromedp.Call(tabCtx, page.SetDocumentContent, page.SetDocumentContentParams{
		FrameID: ft.FrameTree.Frame.ID,
		HTML:    htmlContent,
	}); err != nil {
		return fmt.Errorf("set slide HTML: %w", err)
	}

	shot, err := chromedp.Call(tabCtx, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format: page.CaptureScreenshotFormatPng,
	})
	if err != nil {
		return fmt.Errorf("capture slide PNG: %w", err)
	}
	return os.WriteFile(outPath, shot.Data, 0o600)
}

var cardTemplate = template.Must(template.New("card").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><style>
* { box-sizing: border-box; margin: 0; padding: 0; }
html, body { width: 1920px; height: 1080px; overflow: hidden; }
body {
  display: flex; flex-direction: column; justify-content: center; padding: 140px 160px;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Display", ui-sans-serif, system-ui, sans-serif;
  background: radial-gradient(circle at 82% 18%, #1e3a2f 0%, #0f1715 58%, #090d0c 100%);
  color: #f4f7f5;
}
.eyebrow {
  text-transform: uppercase; letter-spacing: 0.22em; font-size: 22px; font-weight: 600;
  color: #86efac; margin-bottom: 28px;
}
h1 {
  font-size: 92px; font-weight: 650; letter-spacing: -0.03em; line-height: 1.06;
  max-width: 1400px;
}
.subtitle {
  margin-top: 34px; font-size: 36px; font-weight: 400; line-height: 1.4;
  color: #b5c4bc; max-width: 1200px;
}
.rule {
  margin-top: 56px; width: 120px; height: 5px; border-radius: 3px; background: #4ade80;
}
</style></head><body>
  <div class="eyebrow">{{.Kind}}</div>
  <h1>{{.Title}}</h1>
  {{if .Subtitle}}<div class="subtitle">{{.Subtitle}}</div>{{end}}
  <div class="rule"></div>
</body></html>`))

var diffTemplate = template.Must(template.New("diff").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><style>
* { box-sizing: border-box; margin: 0; padding: 0; }
html, body { width: 1920px; height: 1080px; overflow: hidden; }
body {
  display: flex; flex-direction: column; padding: 64px 84px;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Display", ui-sans-serif, system-ui, sans-serif;
  background: #0d1117; color: #e6edf3;
}
header {
  display: flex; align-items: baseline; justify-content: space-between;
  padding-bottom: 26px; border-bottom: 1px solid #30363d; margin-bottom: 26px;
}
h1 { font-size: 40px; font-weight: 600; letter-spacing: -0.02em; }
.meta {
  font-family: "SF Mono", ui-monospace, Menlo, monospace; font-size: 20px; color: #8b949e;
}
.badge {
  display: inline-block; padding: 4px 12px; border-radius: 6px; background: #161b22;
  border: 1px solid #30363d; color: #c9d1d9; margin-left: 10px;
}
.code {
  flex: 1; background: #161b22; border: 1px solid #30363d; border-radius: 14px;
  padding: 24px 0; overflow: hidden;
  font-family: "SF Mono", ui-monospace, Menlo, monospace; font-size: 21px; line-height: 1.48;
}
.line { white-space: pre; padding: 1px 28px; overflow: hidden; text-overflow: ellipsis; }
.line.add { background: rgba(46, 160, 67, 0.20); color: #aff5b4; }
.line.del { background: rgba(248, 81, 73, 0.20); color: #ffdcd7; }
.line.hunk { background: rgba(56, 139, 253, 0.16); color: #79c0ff; padding-top: 6px; padding-bottom: 6px; }
.line.ctx { color: #c9d1d9; }
</style></head><body>
  <header>
    <h1>{{.Title}}</h1>
    <div class="meta">{{.Path}}<span class="badge">{{.Base}} → {{.Head}}</span></div>
  </header>
  <div class="code">
    {{range .Lines}}<div class="line {{.Kind}}">{{.Text}}</div>{{end}}
  </div>
</body></html>`))

var cameraOverlayTemplate = template.Must(template.New("cameraOverlay").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><style>
* { box-sizing: border-box; margin: 0; padding: 0; }
html, body { width: 1920px; height: 1080px; overflow: hidden; background: transparent; position: relative; }
.dim-hole {
  position: absolute; border-radius: 14px;
  box-shadow: 0 0 0 9999px rgba(8, 12, 16, 0.56);
}
.highlight-box {
  position: absolute; border-radius: 12px;
  border: 4px solid #22c55e;
  box-shadow: 0 0 0 4px rgba(34, 197, 94, 0.28), 0 8px 28px rgba(0, 0, 0, 0.25);
}
</style></head><body>
{{if .DimStyle}}<div class="dim-hole" style="{{.DimStyle}}"></div>{{end}}
{{if .HighlightStyle}}<div class="highlight-box" style="{{.HighlightStyle}}"></div>{{end}}
</body></html>`))

var calloutOverlayTemplate = template.Must(template.New("calloutOverlay").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><style>
* { box-sizing: border-box; margin: 0; padding: 0; }
html, body { width: 1920px; height: 1080px; overflow: hidden; background: transparent; position: relative; }
.callout {
  position: absolute; max-width: 680px;
  padding: 16px 24px; border-radius: 14px;
  background: rgba(15, 23, 20, 0.92); color: #f8fafc;
  border: 1.5px solid rgba(74, 222, 128, 0.65);
  box-shadow: 0 16px 40px rgba(0, 0, 0, 0.42);
  font: 600 24px/1.35 -apple-system, BlinkMacSystemFont, "SF Pro Display", ui-sans-serif, system-ui, sans-serif;
}
</style></head><body>
<div class="callout" style="{{.Style}}">{{.Text}}</div>
</body></html>`))
