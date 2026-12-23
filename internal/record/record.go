package record

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/config"
	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/render"
	"github.com/r13v/reel/internal/review"
	"github.com/r13v/reel/internal/scene"
	"github.com/r13v/reel/internal/tts"
)

type Options struct {
	Attach   bool
	OutDir   string
	Log      io.Writer
	Video    scene.Video
	Viewport *scene.Size
}

type Result struct {
	Render    *render.Result
	Review    *review.Report
	ReviewDir string
}

type run struct {
	opts          Options
	sc            *scene.Scene
	vp            scene.Viewport
	theme         scene.Theme
	video         scene.Video
	resolvedVideo scene.ResolvedVideo
	auth          *browser.Auth
	failDir       string
	warnings      []string
}

func prepare(ctx context.Context, scenePath string, opts Options) (*run, error) {
	failDir := filepath.Join(opts.OutDir, "fail")
	if err := os.RemoveAll(failDir); err != nil {
		return nil, fmt.Errorf("remove old fail report: %w", err)
	}
	sc, err := scene.Load(scenePath)
	if err != nil {
		return nil, err
	}
	userCfg, err := loadUserConfig()
	if err != nil {
		return nil, err
	}
	theme := scene.DefaultTheme().Merge(userCfg.Theme).Merge(sc.Theme)
	video := userCfg.Video.Merge(sc.Video).Merge(opts.Video).Trimmed()
	if err := video.Validate(); err != nil {
		return nil, err
	}
	if err := checkMockFiles(sc); err != nil {
		return nil, err
	}
	if err := checkDiffs(ctx, sc); err != nil {
		return nil, err
	}
	auth, err := sceneAuth(sc)
	if err != nil {
		return nil, err
	}
	vp, err := sc.Viewport()
	if err != nil {
		return nil, err
	}
	if opts.Viewport != nil {
		if opts.Viewport.Width < 1 || opts.Viewport.Height < 1 || opts.Viewport.Width > 3840 || opts.Viewport.Height > 3840 {
			return nil, fmt.Errorf("viewport: width and height must be from 1 to 3840, got %dx%d", opts.Viewport.Width, opts.Viewport.Height)
		}
		vp.Width, vp.Height = opts.Viewport.Width, opts.Viewport.Height
		if w, h := vp.FrameSize(); w > 8192 || h > 8192 {
			return nil, fmt.Errorf("viewport x deviceScaleFactor is %dx%d; the video can be at most 8192 pixels on a side", w, h)
		}
	}
	return &run{
		opts:          opts,
		sc:            sc,
		vp:            vp,
		theme:         theme,
		video:         video,
		resolvedVideo: video.Resolve(),
		auth:          auth,
		failDir:       failDir,
	}, nil
}

func checkDiffs(ctx context.Context, sc *scene.Scene) error {
	for i, b := range sc.Beats {
		if b.Diff == nil {
			continue
		}
		if err := browser.CheckDiff(ctx, sc.Dir, *b.Diff); err != nil {
			return fmt.Errorf("beat[%d] diff: %w", i, err)
		}
	}
	return nil
}

func (r *run) logf(format string, args ...any) {
	fmt.Fprintf(r.opts.Log, format, args...)
}

func (r *run) warnUnusedMocks(sess *browser.Session) {
	for _, m := range sess.UnusedMocks() {
		w := "mock rule of the scene matched no request: " + m
		r.warnings = append(r.warnings, w)
		r.logf("[warning] %s\n", w)
	}
}

func (r *run) openSession(ctx context.Context, headless bool) (*browser.Session, error) {
	return browser.Open(ctx, browser.Options{
		Headless:      headless,
		Attach:        r.opts.Attach,
		HideSelectors: r.sc.Hide,
		HUD:           r.sc.HUD,
		Theme:         r.theme,
		Auth:          r.auth,
		Viewport:      r.vp,
		Video:         r.video,
	})
}

func (r *run) failWithReport(sess *browser.Session, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	path, reportErr := sess.WriteFailReport(r.failDir, err)
	if reportErr != nil {
		return fmt.Errorf("%w\n(fail report not written: %w)", err, reportErr)
	}
	return fmt.Errorf("%w\nfail report: %s", err, path)
}

func Preview(ctx context.Context, scenePath string, opts Options) error {
	r, err := prepare(ctx, scenePath, opts)
	if err != nil {
		return err
	}
	sess, err := r.openSession(ctx, false)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()

	err = sess.PreviewScene(ctx, r.sc, func(idx int, beat scene.Beat) {
		r.logf("[preview] beat %d/%d %s\n", idx+1, len(r.sc.Beats), beatLabel(beat))
	})
	if err != nil {
		return r.failWithReport(sess, err)
	}
	r.warnUnusedMocks(sess)
	return nil
}

func Record(ctx context.Context, scenePath string, opts Options) (*Result, error) {
	reviewDir := filepath.Join(opts.OutDir, "review")
	if err := review.Clean(reviewDir); err != nil {
		return nil, err
	}
	r, err := prepare(ctx, scenePath, opts)
	if err != nil {
		return nil, err
	}
	if _, err := browser.CheckChrome(ctx); err != nil {
		return nil, err
	}

	inputs := make([]render.BeatInput, len(r.sc.Beats))
	for i, b := range r.sc.Beats {
		inputs[i] = render.BeatInput{Index: i, Beat: b}
	}
	if err := r.synthesize(ctx, inputs); err != nil {
		return nil, err
	}

	workDir, err := os.MkdirTemp("", "reel-capture-*")
	if err != nil {
		return nil, fmt.Errorf("create capture temp dir: %w", err)
	}
	defer os.RemoveAll(workDir)

	if err := r.capture(ctx, inputs, workDir); err != nil {
		return nil, err
	}

	r.logf("[render] encoding video.mp4, subtitles, and transcript...\n")
	renderRes, err := render.Render(ctx, inputs, render.Options{
		OutDir:   opts.OutDir,
		Title:    r.sc.Title,
		Theme:    r.theme,
		Viewport: r.vp,
		Video:    r.video,
	})
	if err != nil {
		return nil, err
	}
	r.logf("[render] done (%d/%d beat clips cached)\n", renderRes.CachedBeats, len(inputs))

	if !r.resolvedVideo.Review {
		return &Result{Render: renderRes}, nil
	}

	r.logf("[review] analyzing %s...\n", renderRes.VideoPath)
	rep, err := review.Generate(ctx, renderRes.VideoPath, renderRes.Timeline, r.warnings, reviewDir)
	if err != nil {
		return nil, err
	}
	return &Result{Render: renderRes, Review: rep, ReviewDir: reviewDir}, nil
}

func (r *run) synthesize(ctx context.Context, inputs []render.BeatInput) error {
	if !slices.ContainsFunc(inputs, func(in render.BeatInput) bool { return strings.TrimSpace(in.Beat.Say) != "" }) {
		return nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	env, err := tts.LoadEnv(cwd, r.sc.Dir)
	if err != nil {
		return fmt.Errorf("load config/.env: %w", err)
	}
	synth, err := tts.NewSynthesizer(r.sc.Voice, env)
	if err != nil {
		return err
	}

	cached, total := 0, 0
	for i := range inputs {
		text := strings.TrimSpace(inputs[i].Beat.Say)
		if text == "" {
			continue
		}
		total++
		res, err := synth.Synthesize(ctx, text)
		if err != nil {
			return fmt.Errorf("beat[%d] TTS: %w", i, err)
		}
		inputs[i].AudioPath = res.CachePath
		inputs[i].AudioDuration = res.PCM.Duration()
		if res.Cached {
			cached++
		}
	}
	r.logf("[tts] %d/%d beats ready (%d cached)\n", total, total, cached)
	return nil
}

func beatTargets(inputs []render.BeatInput) []time.Duration {
	targets := make([]time.Duration, len(inputs))
	for i, in := range inputs {
		targets[i] = in.AudioDuration
		if d := in.Beat.Duration; d != nil && d.Duration > targets[i] {
			targets[i] = d.Duration
		}
	}
	return targets
}

func (r *run) capture(ctx context.Context, inputs []render.BeatInput, workDir string) error {
	sess, err := r.openSession(ctx, !r.opts.Attach)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()

	r.logf("[capture] recording %d beats...\n", len(inputs))
	caps, err := sess.RecordScene(ctx, r.sc, beatTargets(inputs), filepath.Join(workDir, "frames"))
	if err != nil {
		return r.failWithReport(sess, err)
	}
	r.warnUnusedMocks(sess)
	for i := range inputs {
		inputs[i].Capture = caps[i]
	}

	if err := r.renderSlides(ctx, sess, inputs, workDir); err != nil {
		return err
	}
	if err := r.renderOverlays(ctx, sess, inputs, workDir); err != nil {
		return err
	}
	if err := sess.Close(); err != nil {
		return fmt.Errorf("close Chrome cleanly: %w", err)
	}
	return nil
}

func (r *run) renderSlides(ctx context.Context, sess *browser.Session, inputs []render.BeatInput, workDir string) error {
	for i := range inputs {
		b := inputs[i].Beat
		switch {
		case b.Card != nil:
			p := filepath.Join(workDir, "slides", fmt.Sprintf("beat_%03d_card.png", i))
			if err := sess.RenderCard(ctx, *b.Card, r.theme, p); err != nil {
				return fmt.Errorf("beat[%d] card: %w", i, err)
			}
			inputs[i].SlidePath = p
		case b.Diff != nil:
			p := filepath.Join(workDir, "slides", fmt.Sprintf("beat_%03d_diff.png", i))
			if err := sess.RenderDiff(ctx, r.sc.Dir, *b.Diff, r.theme, p); err != nil {
				return fmt.Errorf("beat[%d] diff: %w", i, err)
			}
			inputs[i].SlidePath = p
		}
	}
	return nil
}

func (r *run) renderOverlays(ctx context.Context, sess *browser.Session, inputs []render.BeatInput, workDir string) error {
	for i := range inputs {
		in := &inputs[i]
		b, c := in.Beat, in.Capture
		if b.IsSlide() {
			continue
		}
		if b.Camera != nil && (c.DimRect != nil || c.HighlightRect != nil) {
			p := filepath.Join(workDir, "overlays", fmt.Sprintf("beat_%03d_camera.png", i))
			if err := sess.RenderCameraOverlay(ctx, c.DimRect, c.HighlightRect, r.theme, p); err != nil {
				return fmt.Errorf("beat[%d] camera overlay: %w", i, err)
			}
			in.CameraOverlayPath = p
		}
		if b.Callout != nil {
			p := filepath.Join(workDir, "overlays", fmt.Sprintf("beat_%03d_callout.png", i))
			target := c.CalloutRect
			if target != nil && b.Camera != nil && b.Camera.Zoom != nil && c.ZoomRect != nil {
				zoomed := transformRectForZoom(*target, *c.ZoomRect, b.Camera.Zoom.EffectiveScale(), r.vp)
				target = &zoomed
			}
			if err := sess.RenderCalloutOverlay(ctx, *b.Callout, target, r.theme, p); err != nil {
				return fmt.Errorf("beat[%d] callout overlay: %w", i, err)
			}
			in.CalloutOverlayPath = p
		}
	}
	return nil
}

func transformRectForZoom(target, zoomTarget media.Rect, scale float64, vp scene.Viewport) media.Rect {
	w := float64(vp.Width)
	h := float64(vp.Height)
	cropW := w / scale
	cropH := h / scale
	cx, cy := zoomTarget.Center()
	cropX := min(max(cx-cropW/2, 0), w-cropW)
	cropY := min(max(cy-cropH/2, 0), h-cropH)
	return media.Rect{
		X: (target.X - cropX) * scale,
		Y: (target.Y - cropY) * scale,
		W: target.W * scale,
		H: target.H * scale,
	}
}

func loadUserConfig() (*config.Config, error) {
	cfgPath, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	userCfg, _, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	return userCfg, nil
}

func beatLabel(beat scene.Beat) string {
	switch {
	case beat.Chapter != "":
		return beat.Chapter
	case beat.Say != "":
		return beat.Say
	case beat.Card != nil:
		return fmt.Sprintf("card(%s): %s", beat.Card.Kind, beat.Card.Title)
	case beat.Diff != nil:
		return fmt.Sprintf("diff: %s", beat.Diff.Path)
	}
	return ""
}
