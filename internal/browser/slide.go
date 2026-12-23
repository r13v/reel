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

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/scene"
)

type transparentRGBA struct {
	R int     `json:"r"`
	G int     `json:"g"`
	B int     `json:"b"`
	A float64 `json:"a"`
}

type setTransparentBGParams struct {
	Color *transparentRGBA `json:"color,omitempty"`
}

type slideRenderState struct {
	active      bool
	frameID     cdp.FrameID
	transparent bool
	configured  bool
}

var setTransparentBG = cdp.Command[setTransparentBGParams, cdp.Empty]{
	Method: "Emulation.setDefaultBackgroundColorOverride",
}

type themeCSS struct {
	Accent     template.CSS
	Background template.CSS
	Text       template.CSS
}

func resolveThemeCSS(theme scene.Theme) (themeCSS, error) {
	resolved := scene.DefaultTheme().Merge(theme.Trimmed())
	if err := resolved.Validate(); err != nil {
		return themeCSS{}, err
	}
	return themeCSS{
		//nolint:gosec // G203: theme colors are strictly validated as #RRGGBB hex strings above
		Accent: template.CSS(resolved.Accent),
		//nolint:gosec // G203: theme colors are strictly validated as #RRGGBB hex strings above
		Background: template.CSS(resolved.Background),
		//nolint:gosec // G203: theme colors are strictly validated as #RRGGBB hex strings above
		Text: template.CSS(resolved.Text),
	}, nil
}

type cardView struct {
	Kind     string
	Title    string
	Subtitle string
	Theme    themeCSS
}

func (s *Session) RenderCard(ctx context.Context, card scene.Card, theme scene.Theme, outPath string) error {
	tCSS, err := resolveThemeCSS(theme)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := cardTemplate.Execute(&buf, cardView{
		Kind:     card.Kind,
		Title:    card.Title,
		Subtitle: card.Subtitle,
		Theme:    tCSS,
	}); err != nil {
		return fmt.Errorf("render card HTML: %w", err)
	}
	return s.renderHTML(ctx, buf.String(), outPath, false)
}

type diffLine struct {
	Kind string
	Text string
}

type diffView struct {
	Title string
	Path  string
	Base  string
	Head  string
	Lines []diffLine
	Theme themeCSS
}

func (s *Session) RenderDiff(ctx context.Context, repoDir string, diff scene.Diff, theme scene.Theme, outPath string) error {
	tCSS, err := resolveThemeCSS(theme)
	if err != nil {
		return err
	}
	lines, err := readDiff(ctx, repoDir, diff)
	if err != nil {
		return err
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
		Theme: tCSS,
	}); err != nil {
		return fmt.Errorf("render diff HTML: %w", err)
	}
	if err := s.setSlideHTML(ctx, buf.String(), false); err != nil {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := run(callCtx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[any](jsCutDiff)); err != nil {
		return fmt.Errorf("fit the diff to the slide: %w", err)
	}
	return s.saveSlide(ctx, outPath)
}

const jsCutDiff = `(() => {
	const code = document.querySelector('.code'), lines = [...code.children];
	const bottom = (el) => el.getBoundingClientRect().bottom;
	const end = bottom(code) - parseFloat(getComputedStyle(code).paddingBottom);
	if (bottom(lines.at(-1)) > end) {
	  const more = document.createElement('div');
	  more.className = 'line more';
	  more.textContent = '…';
	  code.append(more);
	  const room = end - more.getBoundingClientRect().height;
	  const cut = lines.filter((l) => bottom(l) > room);
	  cut.forEach((l) => l.remove());
	  more.textContent = '… ' + cut.length + ' more lines';
	}
})()`

func CheckDiff(ctx context.Context, repoDir string, diff scene.Diff) error {
	_, err := readDiff(ctx, repoDir, diff)
	return err
}

func readDiff(ctx context.Context, repoDir string, diff scene.Diff) ([]diffLine, error) {
	rootCmd := exec.CommandContext(ctx, "git", "-C", repoDir, "rev-parse", "--show-toplevel")
	rootOut, err := rootCmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("resolve git repository root from %s: %w (%s)", repoDir, err, strings.TrimSpace(string(rootOut)))
	}
	repoRoot := strings.TrimSpace(string(rootOut))

	for _, ref := range []string{diff.Base, diff.Head} {
		cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "rev-parse", "--verify", ref+"^{commit}")
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("invalid git commit ref %q: %w (%s)", ref, err, strings.TrimSpace(string(out)))
		}
	}

	if !gitBlobExists(ctx, repoRoot, diff.Base, diff.Path) && !gitBlobExists(ctx, repoRoot, diff.Head, diff.Path) {
		return nil, fmt.Errorf("git path %q not found in either %s or %s", diff.Path, diff.Base, diff.Head)
	}

	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "diff", "--no-color", "--unified=4", diff.Base, diff.Head, "--", diff.Path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git diff %s..%s -- %s failed: %w (%s)", diff.Base, diff.Head, diff.Path, err, strings.TrimSpace(string(out)))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no differences between %s and %s", diff.Path, diff.Base, diff.Head)
	}
	return parseDiff(string(out)), nil
}

func parseDiff(out string) []diffLine {
	var lines []diffLine
	inHunk := false
	for raw := range strings.SplitSeq(strings.TrimRight(out, "\n"), "\n") {
		kind := "ctx"
		if strings.HasPrefix(raw, "diff --git") {
			inHunk = false
		}
		switch {
		case strings.HasPrefix(raw, "@@"):
			kind = "hunk"
			inHunk = true
		case !inHunk:
			if strings.HasPrefix(raw, "diff --git") || strings.HasPrefix(raw, "index ") ||
				strings.HasPrefix(raw, "--- ") || strings.HasPrefix(raw, "+++ ") {
				continue
			}
		case strings.HasPrefix(raw, "+"):
			kind = "add"
		case strings.HasPrefix(raw, "-"):
			kind = "del"
		}
		lines = append(lines, diffLine{Kind: kind, Text: raw})
	}
	return lines
}

func gitBlobExists(ctx context.Context, repoRoot, ref, path string) bool {
	spec := fmt.Sprintf("%s:%s", ref, path)
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "cat-file", "-e", spec)
	return cmd.Run() == nil
}

type cameraOverlayView struct {
	DimStyle       template.CSS
	HighlightStyle template.CSS
	Theme          themeCSS
}

func (s *Session) RenderCameraOverlay(ctx context.Context, dim, highlight *media.Rect, theme scene.Theme, outPath string) error {
	tCSS, err := resolveThemeCSS(theme)
	if err != nil {
		return err
	}
	rectCSS := func(r *media.Rect) template.CSS {
		if r == nil {
			return ""
		}
		//nolint:gosec // G203: CSS string contains only numeric viewport coordinates formatted in Go
		return template.CSS(fmt.Sprintf("left:%.1fpx;top:%.1fpx;width:%.1fpx;height:%.1fpx;", r.X, r.Y, r.W, r.H))
	}
	var buf bytes.Buffer
	if err := cameraOverlayTemplate.Execute(&buf, cameraOverlayView{
		DimStyle:       rectCSS(s.padRect(dim, 12)),
		HighlightStyle: rectCSS(s.padRect(highlight, 8)),
		Theme:          tCSS,
	}); err != nil {
		return fmt.Errorf("render camera overlay HTML: %w", err)
	}
	return s.renderHTML(ctx, buf.String(), outPath, true)
}

type calloutOverlayView struct {
	Text  string
	Style template.CSS
	Theme themeCSS
}

func (s *Session) RenderCalloutOverlay(ctx context.Context, callout scene.Callout, target *media.Rect, theme scene.Theme, outPath string) error {
	tCSS, err := resolveThemeCSS(theme)
	if err != nil {
		return err
	}
	//nolint:gosec // G203: CSS string contains only static positions and numeric coordinates formatted in Go
	style := template.CSS(computeCalloutPosition(target, callout.Position, float64(s.screen.vp.Width), float64(s.screen.vp.Height)))
	var buf bytes.Buffer
	if err := calloutOverlayTemplate.Execute(&buf, calloutOverlayView{
		Text:  callout.Text,
		Style: style,
		Theme: tCSS,
	}); err != nil {
		return fmt.Errorf("render callout overlay HTML: %w", err)
	}
	return s.renderHTML(ctx, buf.String(), outPath, true)
}

func (s *Session) padRect(r *media.Rect, pad float64) *media.Rect {
	if r == nil {
		return nil
	}
	x := max(0.0, r.X-pad)
	y := max(0.0, r.Y-pad)
	w := min(float64(s.screen.vp.Width)-x, r.W+2*pad)
	h := min(float64(s.screen.vp.Height)-y, r.H+2*pad)
	return &media.Rect{X: x, Y: y, W: w, H: h}
}

func computeCalloutPosition(target *media.Rect, pos string, vw, vh float64) string {
	pw := min(420, vw-112)
	m := min(60, (vw-pw)/2)
	half := min(260, vw/2)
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
		if target.Y+target.H+110 < vh {
			pos = "bottom"
		} else {
			pos = "top"
		}
	}
	cx, cy := target.Center()
	clampX := func(x float64) float64 { return min(max(x, half), vw-half) }
	clampY := func(y float64) float64 { return min(max(y, 64), vh-110) }

	switch pos {
	case "top":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translate(-50%%, -100%%);", clampX(cx), max(72.0, target.Y-20))
	case "left":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translate(-100%%, -50%%);", max(pw, target.X-24), clampY(cy))
	case "right":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateY(-50%%);", min(vw-pw-20, target.X+target.W+24), clampY(cy))
	case "top-left":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateY(-100%%);", min(max(target.X, 40), vw-pw-m), max(72.0, target.Y-20))
	case "top-right":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translate(-100%%, -100%%);", max(target.X+target.W, pw+m), max(72.0, target.Y-20))
	case "bottom-left":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx;", min(max(target.X, 40), vw-pw-m), min(target.Y+target.H+20, vh-110))
	case "bottom-right":
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateX(-100%%);", max(target.X+target.W, pw+m), min(target.Y+target.H+20, vh-110))
	default:
		return fmt.Sprintf("left: %.0fpx; top: %.0fpx; transform: translateX(-50%%);", clampX(cx), min(target.Y+target.H+20, vh-110))
	}
}

func (s *Session) enterSlideMode(ctx context.Context) error {
	if s.slideState.active {
		return nil
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if s.active.overlayScriptID != "" {
		if _, err := call(callCtx, page.RemoveScriptToEvaluateOnNewDocument, page.RemoveScriptToEvaluateOnNewDocumentParams{
			Identifier: s.active.overlayScriptID,
		}); err != nil {
			return fmt.Errorf("remove overlay script for slides: %w", err)
		}
		s.active.overlayScriptID = ""
	}
	if err := chromedp.Do(callCtx, chromedp.Navigate("about:blank")); err != nil {
		return fmt.Errorf("reset tab for slides: %w", err)
	}
	ft, err := call(callCtx, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return fmt.Errorf("get slide frame tree: %w", err)
	}
	s.slideState = slideRenderState{
		active:  true,
		frameID: ft.FrameTree.Frame.ID,
	}
	return nil
}

func (s *Session) exitSlideMode(ctx context.Context) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := call(callCtx, setTransparentBG, setTransparentBGParams{}); err != nil {
		return fmt.Errorf("restore page background: %w", err)
	}
	if err := s.screen.emulatePage(callCtx); err != nil {
		return err
	}
	script, err := s.overlayScript()
	if err != nil {
		return err
	}
	idRes, err := call(callCtx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: script,
	})
	if err != nil {
		return fmt.Errorf("reinstall cursor/HUD overlay script: %w", err)
	}
	s.active.overlayScriptID = idRes.Identifier
	s.slideState = slideRenderState{}
	return nil
}

func (s *Session) renderHTML(ctx context.Context, htmlContent, outPath string, transparent bool) error {
	if err := s.setSlideHTML(ctx, htmlContent, transparent); err != nil {
		return err
	}
	return s.saveSlide(ctx, outPath)
}

func (s *Session) setSlideHTML(ctx context.Context, htmlContent string, transparent bool) error {
	if err := s.enterSlideMode(ctx); err != nil {
		return err
	}
	callCtx, cancelCall := s.bindContext(ctx)
	defer cancelCall()

	if !s.slideState.configured || s.slideState.transparent != transparent {
		metrics := s.screen.cardMetrics()
		if transparent {
			metrics = s.screen.overlayMetrics()
		}
		if _, err := call(callCtx, emulation.SetDeviceMetricsOverride, metrics); err != nil {
			return fmt.Errorf("size slide tab: %w", err)
		}
		var bgParams setTransparentBGParams
		if transparent {
			bgParams.Color = &transparentRGBA{R: 0, G: 0, B: 0, A: 0}
		}
		if _, err := call(callCtx, setTransparentBG, bgParams); err != nil {
			return fmt.Errorf("set slide background: %w", err)
		}
		s.slideState.transparent = transparent
		s.slideState.configured = true
	}

	if _, err := call(callCtx, page.SetDocumentContent, page.SetDocumentContentParams{
		FrameID: s.slideState.frameID,
		HTML:    htmlContent,
	}); err != nil {
		return fmt.Errorf("set slide HTML: %w", err)
	}
	return nil
}

func (s *Session) saveSlide(ctx context.Context, outPath string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil {
		return fmt.Errorf("create slide output dir: %w", err)
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	shot, err := call(callCtx, page.CaptureScreenshot, page.CaptureScreenshotParams{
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
html, body { width: 100vw; height: 100vh; overflow: hidden; }
body {
  display: flex; flex-direction: column; justify-content: center; padding: 140px 160px;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Display", ui-sans-serif, system-ui, sans-serif;
  background: radial-gradient(circle at 82% 18%, color-mix(in srgb, {{.Theme.Accent}} 22%, {{.Theme.Background}}) 0%, {{.Theme.Background}} 62%, color-mix(in srgb, {{.Theme.Background}} 82%, #000000) 100%);
  color: {{.Theme.Text}};
}
.eyebrow {
  text-transform: uppercase; letter-spacing: 0.22em; font-size: 22px; font-weight: 600;
  color: {{.Theme.Accent}}; margin-bottom: 28px;
}
h1 {
  font-size: 92px; font-weight: 650; letter-spacing: -0.03em; line-height: 1.06;
  max-width: 1400px;
}
.subtitle {
  margin-top: 34px; font-size: 36px; font-weight: 400; line-height: 1.4;
  color: color-mix(in srgb, {{.Theme.Text}} 70%, {{.Theme.Background}}); max-width: 1200px;
}
.rule {
  margin-top: 56px; width: 120px; height: 5px; border-radius: 3px; background: {{.Theme.Accent}};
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
html, body { width: 100vw; height: 100vh; overflow: hidden; }
body {
  display: flex; flex-direction: column; padding: 64px 84px;
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Display", ui-sans-serif, system-ui, sans-serif;
  background: {{.Theme.Background}}; color: {{.Theme.Text}};
}
header {
  display: flex; align-items: baseline; justify-content: space-between;
  padding-bottom: 26px; border-bottom: 1px solid color-mix(in srgb, {{.Theme.Text}} 15%, {{.Theme.Background}}); margin-bottom: 26px;
}
h1 { font-size: 40px; font-weight: 600; letter-spacing: -0.02em; }
.meta {
  font-family: "SF Mono", ui-monospace, Menlo, monospace; font-size: 20px;
  color: color-mix(in srgb, {{.Theme.Text}} 62%, {{.Theme.Background}});
}
.badge {
  display: inline-block; padding: 4px 12px; border-radius: 6px;
  background: color-mix(in srgb, {{.Theme.Accent}} 14%, {{.Theme.Background}});
  border: 1px solid color-mix(in srgb, {{.Theme.Accent}} 45%, transparent);
  color: {{.Theme.Text}}; margin-left: 10px;
}
.code {
  flex: 1; background: color-mix(in srgb, {{.Theme.Text}} 4%, {{.Theme.Background}});
  border: 1px solid color-mix(in srgb, {{.Theme.Text}} 15%, {{.Theme.Background}}); border-radius: 14px;
  padding: 24px 0; overflow: hidden;
  font-family: "SF Mono", ui-monospace, Menlo, monospace; font-size: 21px; line-height: 1.48;
}
.line { white-space: pre; padding: 1px 28px; overflow: hidden; text-overflow: ellipsis; }
.line.add { background: rgba(46, 160, 67, 0.20); color: #aff5b4; }
.line.del { background: rgba(248, 81, 73, 0.20); color: #ffdcd7; }
.line.hunk {
  background: color-mix(in srgb, {{.Theme.Accent}} 18%, transparent);
  color: color-mix(in srgb, {{.Theme.Accent}} 65%, #ffffff);
  padding-top: 6px; padding-bottom: 6px;
}
.line.ctx { color: color-mix(in srgb, {{.Theme.Text}} 84%, {{.Theme.Background}}); }
.line.more { color: {{.Theme.Accent}}; font-weight: 600; }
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
html, body { width: 100vw; height: 100vh; overflow: hidden; background: transparent; position: relative; }
.dim-hole {
  position: absolute; border-radius: 14px;
  box-shadow: 0 0 0 9999px color-mix(in srgb, {{.Theme.Background}} 64%, transparent);
}
.highlight-box {
  position: absolute; border-radius: 12px;
  border: 4px solid {{.Theme.Accent}};
  box-shadow: 0 0 0 4px color-mix(in srgb, {{.Theme.Accent}} 28%, transparent), 0 8px 28px rgba(0, 0, 0, 0.28);
}
</style></head><body>
{{if .DimStyle}}<div class="dim-hole" style="{{.DimStyle}}"></div>{{end}}
{{if .HighlightStyle}}<div class="highlight-box" style="{{.HighlightStyle}}"></div>{{end}}
</body></html>`))

var calloutOverlayTemplate = template.Must(template.New("calloutOverlay").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><style>
* { box-sizing: border-box; margin: 0; padding: 0; }
html, body { width: 100vw; height: 100vh; overflow: hidden; background: transparent; position: relative; }
.callout {
  position: absolute; max-width: min(680px, calc(100vw - 112px));
  display: inline-flex; align-items: center; gap: 14px;
  padding: 16px 24px; border-radius: 14px;
  background: color-mix(in srgb, {{.Theme.Background}} 92%, transparent); color: {{.Theme.Text}};
  border: 1.5px solid color-mix(in srgb, {{.Theme.Accent}} 68%, transparent);
  box-shadow: 0 16px 40px rgba(0, 0, 0, 0.42);
  font: 600 24px/1.35 -apple-system, BlinkMacSystemFont, "SF Pro Display", ui-sans-serif, system-ui, sans-serif;
}
.callout-dot {
  width: 10px; height: 10px; flex: 0 0 auto; border-radius: 999px;
  background: {{.Theme.Accent}};
  box-shadow: 0 0 0 4px color-mix(in srgb, {{.Theme.Accent}} 25%, transparent);
}
</style></head><body>
<div class="callout" style="{{.Style}}"><span class="callout-dot"></span><span>{{.Text}}</span></div>
</body></html>`))
