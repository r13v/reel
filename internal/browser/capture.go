package browser

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"iter"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/scene"
)

type capturedFrame struct {
	media.Frame
	sum [sha256.Size]byte
}

type screencastRecorder struct {
	sess                     *Session
	framesDir                string
	results                  []media.BeatCapture
	mu                       sync.Mutex
	writeWG                  sync.WaitGroup
	writeErr                 error
	activeBeat               int
	paused                   bool
	beatStartWall            time.Time
	minFrameEpoch            float64
	beatSkipped              time.Duration
	frameSeq                 int
	frames                   [][]capturedFrame
	stopped                  bool
	scaledFrames, fullFrames int
	cancelEvs                context.CancelFunc
	evDone                   chan struct{}
}

func startScreencastRecorder(ctx context.Context, sess *Session, framesDir string, results []media.BeatCapture) (*screencastRecorder, error) {
	rec := &screencastRecorder{
		sess:       sess,
		framesDir:  framesDir,
		results:    results,
		frames:     make([][]capturedFrame, len(results)),
		activeBeat: -1,
	}
	if err := rec.attach(ctx); err != nil {
		return nil, err
	}
	sess.screencast = rec
	return rec, nil
}

func (r *screencastRecorder) attach(ctx context.Context) error {
	evCtx, cancelEvs := r.sess.bindContext(ctx)
	r.cancelEvs = cancelEvs
	r.evDone = make(chan struct{})
	evs := chromedp.Events(evCtx, page.ScreencastFrame)
	go r.eventLoop(evCtx, evs)

	quality := int64(r.sess.video.CaptureQuality)
	params := page.StartScreencastParams{
		Format:        page.StartScreencastFormatJpeg,
		Quality:       &quality,
		EveryNthFrame: r.sess.video.EveryNthFrame,
	}
	if r.sess.screen.downscaled {
		params.MaxWidth = int64(r.sess.screen.outW)
		params.MaxHeight = int64(r.sess.screen.outH)
	}
	if _, err := call(evCtx, page.StartScreencast, params); err != nil {
		cancelEvs()
		<-r.evDone
		return fmt.Errorf("start screencast: %w", err)
	}
	return nil
}

func (r *screencastRecorder) detach() error {
	_, err := call(r.sess.ctx, page.StopScreencast, cdp.Empty{})
	if errors.Is(err, chromedp.ErrTargetDetached) {
		err = nil
	}
	time.Sleep(150 * time.Millisecond)
	r.cancelEvs()
	<-r.evDone
	if err != nil {
		return fmt.Errorf("stop screencast: %w", err)
	}
	return nil
}

func (r *screencastRecorder) recordWriteErr(err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	if r.writeErr == nil {
		r.writeErr = err
	}
	r.mu.Unlock()
}

func (r *screencastRecorder) eventLoop(tabCtx context.Context, evs iter.Seq2[page.EventScreencastFrame, error]) {
	defer close(r.evDone)
	for f, err := range evs {
		if err != nil {
			return
		}
		go func(sid int64) {
			_, err := call(tabCtx, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: sid})
			if err == nil || errors.Is(err, chromedp.ErrTargetDetached) {
				return
			}
			r.mu.Lock()
			stopped := r.stopped
			r.mu.Unlock()
			if !stopped {
				r.recordWriteErr(fmt.Errorf("ack screencast frame: %w", err))
			}
		}(f.SessionID)

		metaTS := f.Metadata.Timestamp.Float64()
		if metaTS <= 0 {
			r.recordWriteErr(errors.New("screencast frame has no timestamp"))
			continue
		}
		fw, fh, err := decodeFrameSize(f.Data)
		if err != nil {
			r.recordWriteErr(err)
			continue
		}
		scaled := r.sess.screen.isScaledFrame(fw, fh, f.Metadata)
		r.mu.Lock()
		if scaled {
			r.scaledFrames++
			r.mu.Unlock()
			continue
		}
		r.fullFrames++
		if r.stopped || r.paused || r.activeBeat < 0 {
			r.mu.Unlock()
			continue
		}
		if metaTS < r.minFrameEpoch {
			r.mu.Unlock()
			continue
		}
		bi := r.activeBeat
		painted := time.Unix(0, int64(metaTS*1e9))
		rel := max(painted.Sub(r.beatStartWall)-r.beatSkipped, 0)
		filePath := r.addFrame(bi, rel, f.Data)
		r.writeWG.Add(1)
		r.mu.Unlock()

		r.recordWriteErr(r.sess.screen.checkFrameSize(fw, fh))
		if err := os.WriteFile(filePath, f.Data, 0o600); err != nil {
			r.recordWriteErr(fmt.Errorf("write screencast frame %s: %w", filePath, err))
		}
		r.writeWG.Done()
	}
}

func (r *screencastRecorder) addFrame(bi int, at time.Duration, data []byte) string {
	r.frameSeq++
	path := filepath.Join(r.framesDir, fmt.Sprintf("b%03d-%06d.jpg", bi, r.frameSeq))
	r.frames[bi] = append(r.frames[bi], capturedFrame{
		Frame: media.Frame{Path: path, Timestamp: at.Seconds()},
		sum:   sha256.Sum256(data),
	})
	return path
}

func paintOrder(frames []capturedFrame) []media.Frame {
	slices.SortStableFunc(frames, func(a, b capturedFrame) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
	frames = slices.CompactFunc(frames, func(a, b capturedFrame) bool { return a.sum == b.sum })
	out := make([]media.Frame, len(frames))
	for i, f := range frames {
		out[i] = f.Frame
	}
	return out
}

func (r *screencastRecorder) captureAnchorFrame(bi int, rel time.Duration) error {
	q := int64(r.sess.video.AnchorQuality)
	params := page.CaptureScreenshotParams{
		Format:  page.CaptureScreenshotFormatJpeg,
		Quality: &q,
	}
	if sc := r.sess.screen; sc.downscaled {
		params.Clip = &page.Viewport{
			X:      0,
			Y:      0,
			Width:  float64(sc.vp.Width),
			Height: float64(sc.vp.Height),
			Scale:  float64(sc.outW) / (float64(sc.vp.Width) * sc.vp.DeviceScaleFactor),
		}
	}
	shot, err := call(r.sess.ctx, page.CaptureScreenshot, params)
	if err != nil {
		return fmt.Errorf("capture anchor frame for beat %d: %w", bi, err)
	}
	if err := r.sess.screen.checkFrame(shot.Data); err != nil {
		return err
	}
	r.mu.Lock()
	filePath := r.addFrame(bi, rel, shot.Data)
	r.mu.Unlock()
	return os.WriteFile(filePath, shot.Data, 0o600)
}

func (r *screencastRecorder) stop() error {
	r.mu.Lock()
	if r.stopped {
		err := r.writeErr
		r.mu.Unlock()
		return err
	}
	r.stopped = true
	r.activeBeat = -1
	r.mu.Unlock()

	r.sess.screencast = nil
	r.recordWriteErr(r.detach())
	r.writeWG.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()
	for i, frames := range r.frames {
		r.results[i].Frames = paintOrder(frames)
	}
	if r.writeErr == nil && r.fullFrames == 0 && r.scaledFrames > 0 {
		return fmt.Errorf("all %d screencast frames are scaled down by Chrome", r.scaledFrames)
	}
	return r.writeErr
}

func (r *screencastRecorder) recordBeat(ctx context.Context, i int, beat scene.Beat, targetDur time.Duration) error {
	if err := r.captureAnchorFrame(i, 0); err != nil {
		return err
	}

	now := time.Now()
	r.mu.Lock()
	r.activeBeat = i
	r.paused = false
	r.beatStartWall = now
	r.minFrameEpoch = float64(now.UnixNano()) / 1e9
	r.beatSkipped = 0
	r.mu.Unlock()

	var skipT0 time.Time
	hooks := ActionHooks{
		OnSkipStart: func() {
			r.mu.Lock()
			r.paused = true
			skipT0 = time.Now()
			r.mu.Unlock()
		},
		OnSkipEnd: func() {
			r.mu.Lock()
			if !skipT0.IsZero() {
				r.beatSkipped += time.Since(skipT0)
				skipT0 = time.Time{}
			}
			rel := max(time.Since(r.beatStartWall)-r.beatSkipped, 0)
			r.mu.Unlock()
			if err := r.captureAnchorFrame(i, rel); err != nil {
				r.recordWriteErr(err)
			}
			r.mu.Lock()
			r.minFrameEpoch = float64(time.Now().UnixNano()) / 1e9
			r.paused = false
			r.mu.Unlock()
		},
	}

	for j, act := range beat.Do {
		if err := r.sess.RunAction(ctx, act, hooks); err != nil {
			return fmt.Errorf("beat[%d].do[%d]: %w", i, j, err)
		}
		if kind, target := describeAction(act); kind != "" {
			r.markAction(i, kind, target)
		}
	}

	r.mu.Lock()
	actionsDone := time.Since(r.beatStartWall) - r.beatSkipped
	r.results[i].ActionsDoneAt = actionsDone
	r.mu.Unlock()
	if len(beat.Do) > 0 {
		if err := r.captureAnchorFrame(i, max(actionsDone, 0)); err != nil {
			return err
		}
	}
	if err := r.sess.captureBeatRects(ctx, beat, &r.results[i]); err != nil {
		return fmt.Errorf("beat[%d]: %w", i, err)
	}

	r.mu.Lock()
	elapsed := time.Since(r.beatStartWall) - r.beatSkipped
	r.mu.Unlock()
	if rem := max(targetDur-elapsed, beat.OverlayHold()); rem > 0 {
		if err := sleepCtx(ctx, rem); err != nil {
			return err
		}
	}

	r.mu.Lock()
	r.results[i].ActualDuration = time.Since(r.beatStartWall) - r.beatSkipped
	r.activeBeat = -1
	r.mu.Unlock()
	if err := r.sess.watch.endDialogScope(); err != nil {
		return fmt.Errorf("beat[%d]: %w", i, err)
	}
	return nil
}

func (s *Session) RecordScene(ctx context.Context, sc *scene.Scene, beatDurations []time.Duration, framesDir string) ([]media.BeatCapture, error) {
	if len(beatDurations) != len(sc.Beats) {
		return nil, fmt.Errorf("beatDurations length %d != beats length %d", len(beatDurations), len(sc.Beats))
	}
	if err := os.MkdirAll(framesDir, 0o750); err != nil {
		return nil, fmt.Errorf("create frames dir %s: %w", framesDir, err)
	}

	if err := s.runSetup(ctx, sc); err != nil {
		return nil, err
	}

	results := make([]media.BeatCapture, len(sc.Beats))
	for i, d := range beatDurations {
		results[i] = media.BeatCapture{
			Index:          i,
			IsSlide:        sc.Beats[i].IsSlide(),
			TargetDuration: d,
		}
	}

	rec, err := startScreencastRecorder(ctx, s, framesDir, results)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rec.stop() }()

	for i, beat := range sc.Beats {
		if beat.IsSlide() {
			results[i].ActualDuration = results[i].TargetDuration
			continue
		}
		if err := rec.recordBeat(ctx, i, beat, results[i].TargetDuration); err != nil {
			return nil, err
		}
	}

	if err := rec.stop(); err != nil {
		return nil, err
	}
	if err := s.checkActionMocks(); err != nil {
		return nil, err
	}
	return results, nil
}

type rectTarget struct {
	field string
	loc   scene.Locator
	dst   **media.Rect
	el    *Element
}

func beatRectTargets(beat scene.Beat, dst *media.BeatCapture) []rectTarget {
	var targets []rectTarget
	if cam := beat.Camera; cam != nil {
		if cam.Zoom != nil {
			targets = append(targets, rectTarget{field: "camera.zoom", loc: cam.Zoom.Locator, dst: &dst.ZoomRect})
		}
		if cam.Highlight != nil {
			targets = append(targets, rectTarget{field: "camera.highlight", loc: *cam.Highlight, dst: &dst.HighlightRect})
		}
		if cam.Dim != nil {
			targets = append(targets, rectTarget{field: "camera.dim", loc: *cam.Dim, dst: &dst.DimRect})
		}
	}
	if beat.Callout != nil && beat.Callout.Target != nil {
		targets = append(targets, rectTarget{field: "callout.target", loc: *beat.Callout.Target, dst: &dst.CalloutRect})
	}
	return targets
}

func (s *Session) captureBeatRects(ctx context.Context, beat scene.Beat, dst *media.BeatCapture) error {
	targets := beatRectTargets(beat, dst)
	if len(targets) == 0 {
		return nil
	}
	defer s.releaseTargets(targets)
	if err := s.resolveTargets(ctx, targets); err != nil {
		return err
	}
	if _, err := s.RefreshRect(targets[0].el); err != nil {
		return fmt.Errorf("%s: %w", targets[0].field, err)
	}
	several := slices.ContainsFunc(targets, func(t rectTarget) bool { return !reflect.DeepEqual(t.loc, targets[0].loc) })
	if several {
		if err := s.scrollToTargets(ctx, targets); err != nil {
			return err
		}
	}
	if err := s.resolveTargets(ctx, targets); err != nil {
		return err
	}
	for _, t := range targets {
		v, err := s.targetView(ctx, t.el, false)
		if err != nil {
			return fmt.Errorf("%s: %w", t.field, err)
		}
		if several && !v.Shown {
			return fmt.Errorf("%s: %s is off screen when the other camera and callout targets of the beat are in view; "+
				"targets of one beat must fit on one screen, so split them into separate beats", t.field, formatLocator(t.loc))
		}
		*t.dst = &v.Rect
	}
	return nil
}

func (s *Session) releaseTargets(targets []rectTarget) {
	for i := range targets {
		s.Release(targets[i].el)
		targets[i].el = nil
	}
}

func (s *Session) resolveTargets(ctx context.Context, targets []rectTarget) error {
	s.releaseTargets(targets)
	for i := range targets {
		el, err := s.waitActionable(ctx, targets[i].loc, actionChecks{})
		if err != nil {
			return fmt.Errorf("%s: %w", targets[i].field, err)
		}
		targets[i].el = el
	}
	return nil
}

func (s *Session) scrollToTargets(ctx context.Context, targets []rectTarget) error {
	scrollEach := func() (top, bottom float64, scrolled bool, err error) {
		top, bottom = math.Inf(1), math.Inf(-1)
		for _, t := range targets {
			v, err := s.targetView(ctx, t.el, true)
			if err != nil {
				return 0, 0, false, fmt.Errorf("%s: %w", t.field, err)
			}
			scrolled = scrolled || v.Scrolled
		}
		for _, t := range targets {
			v, err := s.targetView(ctx, t.el, false)
			if err != nil {
				return 0, 0, false, fmt.Errorf("%s: %w", t.field, err)
			}
			top, bottom = min(top, v.Rect.Y), max(bottom, v.Rect.Y+v.Rect.H)
		}
		return top, bottom, scrolled, nil
	}
	top, bottom, scrolled, err := scrollEach()
	if err != nil || !scrolled {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := run(callCtx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[any](fmt.Sprintf(
		`scrollBy({ top: %f / visualViewport.scale - visualViewport.height / 2, behavior: 'instant' })`, (top+bottom)/2,
	))); err != nil {
		return fmt.Errorf("center the camera and callout targets: %w", err)
	}
	_, _, _, err = scrollEach()
	return err
}

func (s *Session) PreviewScene(ctx context.Context, sc *scene.Scene, onBeat func(idx int, beat scene.Beat)) error {
	if err := s.runSetup(ctx, sc); err != nil {
		return err
	}
	for i, beat := range sc.Beats {
		if onBeat != nil {
			onBeat(i, beat)
		}
		for j, act := range beat.Do {
			if err := s.RunAction(ctx, act, ActionHooks{}); err != nil {
				return fmt.Errorf("beat[%d].do[%d]: %w", i, j, err)
			}
		}
		if err := s.captureBeatRects(ctx, beat, &media.BeatCapture{}); err != nil {
			return fmt.Errorf("beat[%d]: %w", i, err)
		}
		hold := 500 * time.Millisecond
		if len(beat.Do) == 0 {
			hold = 1200 * time.Millisecond
			if beat.Duration != nil {
				hold = beat.Duration.Duration
			}
		}
		if err := sleepCtx(ctx, hold); err != nil {
			return err
		}
		if err := s.watch.endDialogScope(); err != nil {
			return fmt.Errorf("beat[%d]: %w", i, err)
		}
	}
	return s.checkActionMocks()
}

func (s *Session) runSetup(ctx context.Context, sc *scene.Scene) error {
	if sc.URL != "" {
		s.SetBaseURL(sc.URL)
		if err := s.setupNetwork(ctx, sc); err != nil {
			return err
		}
		if sc.Clock != nil {
			start, err := sc.Clock.StartTime()
			if err != nil {
				return err
			}
			if err := s.installClock(start); err != nil {
				return err
			}
		}
		if err := s.checkDialog(s.Navigate(ctx, sc.URL)); err != nil {
			return fmt.Errorf("initial navigation: %w", err)
		}
	}
	for i, act := range sc.Setup {
		if err := s.RunAction(ctx, act, ActionHooks{}); err != nil {
			return fmt.Errorf("setup[%d]: %w", i, err)
		}
	}
	if err := s.watch.endDialogScope(); err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	return nil
}
