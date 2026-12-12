package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/config"
	"github.com/r13v/reel/internal/render"
	"github.com/r13v/reel/internal/review"
	"github.com/r13v/reel/internal/scene"
	"github.com/r13v/reel/internal/tts"
	"github.com/r13v/reel/skill"
)

// version is set at release build time via -ldflags "-X main.version=...".
var version = "dev"

const helpText = `reel — record narrated 60fps web app walkthrough videos from a YAML scene

Usage:
  reel                                    Show this help
  reel --version                          Print version
  reel status                             Check Chrome, embedded ffmpeg, profile, config, and TTS
  reel config set <provider>              Configure TTS credentials/defaults in ~/.reel/config.yaml
  reel config unset <provider>            Remove provider from ~/.reel/config.yaml
  reel config theme [flags]               Customize default accent/background/text colors
  reel config path                        Print config file path
  reel update                             Update reel to the latest release
  reel skill [references/<name>.md]      Print the agent guide (SKILL.md), or a reference it points to
  reel preview [--attach] [--out <dir>] <scene.yaml>
                                          Run scene visibly in Chrome (no TTS, no recording)
  reel record [--attach] [--out <dir>] <scene.yaml>
                                          Narrate, capture, render MP4 + subtitles + out/review/
  reel browser [url]                      Open ~/.reel/chrome visibly for manual login/setup

For LLM agents: run 'reel status' to check setup and 'reel skill' to read the complete YAML schema, locators, pacing, and camera guide.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "reel: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		_, err := fmt.Fprint(stdout, helpText)
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "--version", "version":
		if len(args) != 1 {
			return fmt.Errorf("usage: reel --version")
		}
		_, err := fmt.Fprintln(stdout, version)
		return err
	case "status":
		return runStatus(ctx, args[1:], stdout)
	case "config":
		return runConfig(args[1:], defaultConfigIO(stdout))
	case "update":
		if len(args) != 1 {
			return fmt.Errorf("usage: reel update")
		}
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate current executable: %w", err)
		}
		return runUpdate(ctx, exe, os.Getenv("REEL_RELEASE_BASE_URL"), execCmd, os.Stdin, stdout, os.Stderr)
	case "skill":
		switch len(args) {
		case 1:
			_, err := fmt.Fprint(stdout, skill.Markdown)
			return err
		case 2:
			ref, err := skill.Reference(args[1])
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(stdout, ref)
			return err
		default:
			return fmt.Errorf("usage: reel skill [references/<name>.md]")
		}
	case "preview":
		return runPreview(ctx, args[1:])
	case "record":
		return runRecord(ctx, args[1:])
	case "browser":
		return runBrowser(ctx, args[1:])
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], helpText)
	}
}

func runBrowser(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("browser", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: reel browser [url]")
	}
	var startURL string
	if fs.NArg() == 1 {
		startURL = fs.Arg(0)
	}
	profileDir, err := browser.DefaultProfileDir()
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Opening Chrome with profile %s (close the window when done)...\n", profileDir)
	return browser.OpenInteractive(ctx, profileDir, startURL)
}

func runPreview(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	attach := fs.Bool("attach", false, "attach to running Chrome via chrome://inspect/#remote-debugging")
	outDir := fs.String("out", "out", "output directory for fail/, the report of a failed step")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: reel preview [--attach] [--out <dir>] <scene.yaml>")
	}
	failDir, err := resetFailDir(*outDir)
	if err != nil {
		return err
	}

	sc, err := scene.Load(fs.Arg(0))
	if err != nil {
		return err
	}
	auth, err := sceneAuth(sc)
	if err != nil {
		return err
	}
	vp, err := sc.Viewport()
	if err != nil {
		return err
	}
	resolvedTheme, err := resolveSceneTheme(sc)
	if err != nil {
		return err
	}

	sess, err := browser.Open(ctx, browser.Options{
		Headless:      false,
		Attach:        *attach,
		HideSelectors: sc.Hide,
		HUD:           sc.HUD,
		Theme:         resolvedTheme,
		Auth:          auth,
		Viewport:      vp,
	})
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()

	err = sess.PreviewScene(ctx, sc, func(idx int, beat scene.Beat) {
		fmt.Fprintf(os.Stderr, "[preview] beat %d/%d %s\n", idx+1, len(sc.Beats), beatLabel(beat))
	})
	if err != nil {
		return failWithReport(sess, failDir, err)
	}
	return nil
}

func beatLabel(beat scene.Beat) string {
	if beat.Chapter != "" {
		return beat.Chapter
	}
	if beat.Say != "" {
		return beat.Say
	}
	if beat.Card != nil {
		return fmt.Sprintf("card(%s): %s", beat.Card.Kind, beat.Card.Title)
	}
	if beat.Diff != nil {
		return fmt.Sprintf("diff: %s", beat.Diff.Path)
	}
	return ""
}

func runRecord(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	attach := fs.Bool("attach", false, "attach to running Chrome via chrome://inspect/#remote-debugging")
	outDir := fs.String("out", "out", "output directory for video.mp4, subtitles, transcript, and review/")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: reel record [--attach] [--out <dir>] <scene.yaml>")
	}
	failDir, err := resetFailDir(*outDir)
	if err != nil {
		return err
	}

	sc, err := scene.Load(fs.Arg(0))
	if err != nil {
		return err
	}
	resolvedTheme, err := resolveSceneTheme(sc)
	if err != nil {
		return err
	}

	auth, err := sceneAuth(sc)
	if err != nil {
		return err
	}
	vp, err := sc.Viewport()
	if err != nil {
		return err
	}

	// Verify Chrome before calling any TTS API.
	if _, err := browser.CheckChrome(ctx); err != nil {
		return err
	}

	audioPaths, audioDurs, beatTargets, err := synthesizeScene(ctx, sc)
	if err != nil {
		return err
	}

	workDir, err := os.MkdirTemp("", "reel-capture-*")
	if err != nil {
		return fmt.Errorf("create capture temp dir: %w", err)
	}
	defer os.RemoveAll(workDir)

	inputs, err := captureSceneInputs(ctx, sc, vp, resolvedTheme, auth, *attach, workDir, failDir, audioPaths, audioDurs, beatTargets)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "[render] encoding video.mp4, subtitles, and transcript...\n")
	renderRes, err := render.Render(ctx, inputs, render.Options{
		OutDir:   *outDir,
		Title:    sc.Title,
		Theme:    resolvedTheme,
		Viewport: vp,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "[render] done (%d/%d beat clips cached)\n", renderRes.CachedBeats, len(sc.Beats))

	reviewDir := filepath.Join(*outDir, "review")
	fmt.Fprintf(os.Stderr, "[review] analyzing %s...\n", renderRes.VideoPath)
	rep, err := review.Generate(ctx, renderRes.VideoPath, renderRes.Timeline, reviewDir)
	if err != nil {
		return err
	}

	printRecordSummary(renderRes, rep, reviewDir)
	return nil
}

func synthesizeScene(ctx context.Context, sc *scene.Scene) ([]string, []time.Duration, []time.Duration, error) {
	audioPaths := make([]string, len(sc.Beats))
	audioDurs := make([]time.Duration, len(sc.Beats))
	beatTargets := make([]time.Duration, len(sc.Beats))

	needsVoice := false
	for _, b := range sc.Beats {
		if strings.TrimSpace(b.Say) != "" {
			needsVoice = true
			break
		}
	}

	if needsVoice {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, nil, nil, err
		}
		env, err := tts.LoadEnv(cwd, sc.Dir)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("load config/.env: %w", err)
		}
		synth, err := tts.NewSynthesizer(sc.Voice, env)
		if err != nil {
			return nil, nil, nil, err
		}

		ttsCached, ttsTotal := 0, 0
		for i, b := range sc.Beats {
			text := strings.TrimSpace(b.Say)
			if text == "" {
				continue
			}
			ttsTotal++
			res, err := synth.Synthesize(ctx, text)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("beat[%d] TTS: %w", i, err)
			}
			audioPaths[i] = res.CachePath
			audioDurs[i] = res.PCM.Duration()
			if res.Cached {
				ttsCached++
			}
		}
		fmt.Fprintf(os.Stderr, "[tts] %d/%d beats ready (%d cached)\n", ttsTotal, ttsTotal, ttsCached)
	}

	for i, b := range sc.Beats {
		d := audioDurs[i]
		if b.Duration != nil && b.Duration.Duration > d {
			d = b.Duration.Duration
		}
		beatTargets[i] = d
	}
	return audioPaths, audioDurs, beatTargets, nil
}

func resolveSceneTheme(sc *scene.Scene) (scene.Theme, error) {
	cfgPath, err := config.DefaultPath()
	if err != nil {
		return scene.Theme{}, err
	}
	userCfg, _, err := config.Load(cfgPath)
	if err != nil {
		return scene.Theme{}, err
	}
	return scene.DefaultTheme().Merge(userCfg.Theme).Merge(sc.Theme), nil
}

func captureSceneInputs(
	ctx context.Context,
	sc *scene.Scene,
	vp scene.Viewport,
	theme scene.Theme,
	auth *browser.Auth,
	attach bool,
	workDir string,
	failDir string,
	audioPaths []string,
	audioDurs, beatTargets []time.Duration,
) ([]render.BeatInput, error) {
	sess, err := browser.Open(ctx, browser.Options{
		Headless:      !attach,
		Attach:        attach,
		HideSelectors: sc.Hide,
		HUD:           sc.HUD,
		Theme:         theme,
		Auth:          auth,
		Viewport:      vp,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = sess.Close() }()

	slidePaths, err := renderSceneSlides(ctx, sess, sc, theme, workDir)
	if err != nil {
		return nil, err
	}

	fmt.Fprintf(os.Stderr, "[capture] recording %d beats...\n", len(sc.Beats))
	caps, err := sess.RecordScene(ctx, sc, beatTargets, filepath.Join(workDir, "frames"))
	if err != nil {
		return nil, failWithReport(sess, failDir, err)
	}

	camOverlayPaths, calloutOverlayPaths, err := renderSceneOverlays(ctx, sess, sc, vp, caps, theme, workDir)
	if err != nil {
		return nil, err
	}

	// Shut Chrome down gracefully before rendering so cookies flush to disk immediately.
	if err := sess.Close(); err != nil {
		return nil, fmt.Errorf("close Chrome cleanly: %w", err)
	}

	inputs := make([]render.BeatInput, len(sc.Beats))
	for i, b := range sc.Beats {
		inputs[i] = render.BeatInput{
			Index:              i,
			Beat:               b,
			AudioPath:          audioPaths[i],
			AudioDuration:      audioDurs[i],
			Capture:            caps[i],
			SlidePath:          slidePaths[i],
			CameraOverlayPath:  camOverlayPaths[i],
			CalloutOverlayPath: calloutOverlayPaths[i],
		}
	}
	return inputs, nil
}

func renderSceneSlides(ctx context.Context, sess *browser.Session, sc *scene.Scene, theme scene.Theme, workDir string) ([]string, error) {
	slidePaths := make([]string, len(sc.Beats))
	for i, b := range sc.Beats {
		switch {
		case b.Card != nil:
			p := filepath.Join(workDir, "slides", fmt.Sprintf("beat_%03d_card.png", i))
			if err := sess.RenderCard(ctx, *b.Card, theme, p); err != nil {
				return nil, fmt.Errorf("beat[%d] card: %w", i, err)
			}
			slidePaths[i] = p
		case b.Diff != nil:
			p := filepath.Join(workDir, "slides", fmt.Sprintf("beat_%03d_diff.png", i))
			if err := sess.RenderDiff(ctx, sc.Dir, *b.Diff, theme, p); err != nil {
				return nil, fmt.Errorf("beat[%d] diff: %w", i, err)
			}
			slidePaths[i] = p
		}
	}
	return slidePaths, nil
}

func renderSceneOverlays(ctx context.Context, sess *browser.Session, sc *scene.Scene, vp scene.Viewport, caps []browser.BeatCapture, theme scene.Theme, workDir string) ([]string, []string, error) {
	camOverlayPaths := make([]string, len(sc.Beats))
	calloutOverlayPaths := make([]string, len(sc.Beats))
	for i, b := range sc.Beats {
		if b.IsSlide() {
			continue
		}
		if b.Camera != nil && (caps[i].DimRect != nil || caps[i].HighlightRect != nil) {
			p := filepath.Join(workDir, "overlays", fmt.Sprintf("beat_%03d_camera.png", i))
			if err := sess.RenderCameraOverlay(ctx, caps[i].DimRect, caps[i].HighlightRect, theme, p); err != nil {
				return nil, nil, fmt.Errorf("beat[%d] camera overlay: %w", i, err)
			}
			camOverlayPaths[i] = p
		}
		if b.Callout != nil {
			p := filepath.Join(workDir, "overlays", fmt.Sprintf("beat_%03d_callout.png", i))
			targetRect := caps[i].CalloutRect
			if targetRect != nil && b.Camera != nil && b.Camera.Zoom != nil && caps[i].ZoomRect != nil {
				transformed := transformRectForZoom(*targetRect, *caps[i].ZoomRect, b.Camera.Zoom.Scale, vp)
				targetRect = &transformed
			}
			if err := sess.RenderCalloutOverlay(ctx, *b.Callout, targetRect, theme, p); err != nil {
				return nil, nil, fmt.Errorf("beat[%d] callout overlay: %w", i, err)
			}
			calloutOverlayPaths[i] = p
		}
	}
	return camOverlayPaths, calloutOverlayPaths, nil
}

func printRecordSummary(renderRes *render.Result, rep *review.Report, reviewDir string) {
	fmt.Printf("video:      %s (%.2fs, %dx%d, SAR %s, %s+%s, bt709=%v, %d chapters)\n",
		renderRes.VideoPath, rep.DurationSec, rep.Width, rep.Height, rep.SAR,
		rep.VideoCodec, rep.AudioCodec, rep.ColorBT709, len(rep.Chapters))
	fmt.Printf("loudness:   I=%s LUFS (target -16.0), TP=%s dBTP, LRA=%s LU\n",
		rep.Loudness.IntegratedLUFS, rep.Loudness.TruePeakDBTP, rep.Loudness.LRA)
	fmt.Printf("freezes>4s: %d\n", len(rep.Freezes))
	fmt.Printf("subtitles:  %s, %s\n", renderRes.SRTPath, renderRes.VTTPath)
	fmt.Printf("transcript: %s\n", renderRes.TranscriptPath)
	fmt.Printf("review:     %s (sheet: %s)\n", filepath.Join(reviewDir, "report.md"), filepath.Join(reviewDir, rep.ContactSheet))
}

func transformRectForZoom(target, zoomTarget browser.Rect, scale float64, vp scene.Viewport) browser.Rect {
	if scale <= 1.0 {
		scale = 1.6
	}
	w := float64(vp.Width)
	h := float64(vp.Height)
	cropW := w / scale
	cropH := h / scale
	cx, cy := zoomTarget.Center()
	cropX := min(max(cx-cropW/2, 0), w-cropW)
	cropY := min(max(cy-cropH/2, 0), h-cropH)
	return browser.Rect{
		X: (target.X - cropX) * scale,
		Y: (target.Y - cropY) * scale,
		W: target.W * scale,
		H: target.H * scale,
	}
}

// resetFailDir removes the fail report of an earlier run from outDir, and returns the
// directory for the report of this run.
func resetFailDir(outDir string) (string, error) {
	dir := filepath.Join(outDir, "fail")
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("remove old fail report: %w", err)
	}
	return dir, nil
}

// failWithReport writes the fail report of err, the error of a scene step, to dir and
// names the report in the returned error.
func failWithReport(sess *browser.Session, dir string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	path, reportErr := sess.WriteFailReport(dir, err)
	if reportErr != nil {
		return fmt.Errorf("%w\n(fail report not written: %w)", err, reportErr)
	}
	return fmt.Errorf("%w\nfail report: %s", err, path)
}
