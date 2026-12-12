package browser

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

// Frame is a single captured JPEG frame of the frame size of the scene device, with its beat-relative timestamp in seconds.
type Frame struct {
	Path      string
	Timestamp float64
}

// BeatCapture holds the recorded frames, timing, and render-time target rectangles for one beat.
type BeatCapture struct {
	Index          int
	IsSlide        bool
	TargetDuration time.Duration
	ActualDuration time.Duration
	ActionsDoneAt  time.Duration
	Frames         []Frame
	ZoomRect       *Rect
	HighlightRect  *Rect
	DimRect        *Rect
	CalloutRect    *Rect
}

type screencastRecorder struct {
	sess          *Session
	framesDir     string
	results       []BeatCapture
	mu            sync.Mutex
	writeWG       sync.WaitGroup
	writeErr      error
	activeBeat    int
	paused        bool
	beatStartWall time.Time
	minFrameEpoch float64
	beatSkipped   time.Duration
	frameSeq      int
	stopped       bool
	// scaledFrames and fullFrames count the screencast frames that Chrome scaled down and the others.
	scaledFrames, fullFrames int
	cancelEvs                context.CancelFunc
	evDone                   chan struct{}
}

func startScreencastRecorder(ctx context.Context, sess *Session, framesDir string, results []BeatCapture) (*screencastRecorder, error) {
	rec := &screencastRecorder{
		sess:       sess,
		framesDir:  framesDir,
		results:    results,
		activeBeat: -1,
	}
	if err := rec.attach(ctx); err != nil {
		return nil, err
	}
	sess.screencast = rec
	return rec, nil
}

// attach starts the screencast of the active tab.
func (r *screencastRecorder) attach(ctx context.Context) error {
	evCtx, cancelEvs := r.sess.bindContext(ctx)
	r.cancelEvs = cancelEvs
	r.evDone = make(chan struct{})
	evs := chromedp.Events(evCtx, page.ScreencastFrame)
	go r.eventLoop(evCtx, evs)

	quality := int64(93)
	if _, err := call(evCtx, page.StartScreencast, page.StartScreencastParams{
		Format:  page.StartScreencastFormatJpeg,
		Quality: &quality,
	}); err != nil {
		cancelEvs()
		<-r.evDone
		return fmt.Errorf("start screencast: %w", err)
	}
	return nil
}

// detach stops the screencast of the active tab and its frame events. A tab that closed, such as
// a popup that closed itself, has no screencast left to stop.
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
			// Chrome sends no new frames until the last one is acked.
			// A tab that closed, such as a popup that closed itself, has no frame left to ack.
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
		scaled, err := r.sess.screen.scaledFrame(f.Data, f.Metadata)
		if err != nil {
			r.recordWriteErr(err)
			continue
		}
		r.mu.Lock()
		if scaled {
			r.scaledFrames++
			r.mu.Unlock()
			continue // The video keeps the previous frame.
		}
		r.fullFrames++
		if r.stopped || r.paused || r.activeBeat < 0 {
			r.mu.Unlock()
			continue
		}
		// Drop late frames produced before the current beat started or before skip ended.
		if metaTS > 0 && metaTS < r.minFrameEpoch {
			r.mu.Unlock()
			continue
		}
		bi := r.activeBeat
		rel := max(time.Since(r.beatStartWall)-r.beatSkipped, 0)
		r.frameSeq++
		filePath := filepath.Join(r.framesDir, fmt.Sprintf("b%03d-%06d.jpg", bi, r.frameSeq))
		data := append([]byte(nil), f.Data...)
		r.results[bi].Frames = append(r.results[bi].Frames, Frame{
			Path:      filePath,
			Timestamp: rel.Seconds(),
		})
		r.writeWG.Add(1)
		r.mu.Unlock()

		r.recordWriteErr(r.sess.screen.checkFrame(data))
		if err := os.WriteFile(filePath, data, 0o600); err != nil {
			r.recordWriteErr(fmt.Errorf("write screencast frame %s: %w", filePath, err))
		}
		r.writeWG.Done()
	}
}

func (r *screencastRecorder) captureAnchorFrame(bi int, rel time.Duration) error {
	q := int64(93)
	shot, err := call(r.sess.ctx, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format:  page.CaptureScreenshotFormatJpeg,
		Quality: &q,
	})
	if err != nil {
		return fmt.Errorf("capture anchor frame for beat %d: %w", bi, err)
	}
	if err := r.sess.screen.checkFrame(shot.Data); err != nil {
		return err
	}
	r.mu.Lock()
	r.frameSeq++
	filePath := filepath.Join(r.framesDir, fmt.Sprintf("b%03d-%06d.jpg", bi, r.frameSeq))
	r.results[bi].Frames = append(r.results[bi].Frames, Frame{
		Path:      filePath,
		Timestamp: rel.Seconds(),
	})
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
	if r.writeErr == nil && r.fullFrames == 0 && r.scaledFrames > 0 {
		return fmt.Errorf("all %d screencast frames are scaled down by Chrome", r.scaledFrames)
	}
	return r.writeErr
}

func (r *screencastRecorder) recordBeat(ctx context.Context, i int, beat scene.Beat, targetDur time.Duration) error {
	// Capture an anchor frame at t=0 so even completely static beats have a crisp frame.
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
	}

	r.mu.Lock()
	r.results[i].ActionsDoneAt = time.Since(r.beatStartWall) - r.beatSkipped
	r.mu.Unlock()
	if err := r.sess.captureBeatRects(ctx, beat, &r.results[i]); err != nil {
		return fmt.Errorf("beat[%d]: %w", i, err)
	}

	// Hold remaining narration duration so the next beat starts aligned with its voice line.
	r.mu.Lock()
	elapsed := time.Since(r.beatStartWall) - r.beatSkipped
	r.mu.Unlock()
	if rem := targetDur - elapsed; rem > 0 {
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

// RecordScene executes setup (off-camera) and all beats with live screencast capture.
// beatDurations must have len(sc.Beats) entries specifying target duration for each beat.
func (s *Session) RecordScene(ctx context.Context, sc *scene.Scene, beatDurations []time.Duration, framesDir string) ([]BeatCapture, error) {
	if len(beatDurations) != len(sc.Beats) {
		return nil, fmt.Errorf("beatDurations length %d != beats length %d", len(beatDurations), len(sc.Beats))
	}
	if err := os.MkdirAll(framesDir, 0o750); err != nil {
		return nil, fmt.Errorf("create frames dir %s: %w", framesDir, err)
	}

	if err := s.runSetup(ctx, sc); err != nil {
		return nil, err
	}

	results := make([]BeatCapture, len(sc.Beats))
	for i, d := range beatDurations {
		results[i] = BeatCapture{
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
	return results, nil
}

func (s *Session) captureBeatRects(ctx context.Context, beat scene.Beat, dst *BeatCapture) error {
	measure := func(loc scene.Locator) (*Rect, error) {
		el, err := s.waitActionable(ctx, loc, actionChecks{})
		if err != nil {
			return nil, err
		}
		defer s.Release(el)
		r, err := s.ScreenRect(el)
		if err != nil {
			return nil, err
		}
		return &r, nil
	}

	if beat.Camera != nil {
		if beat.Camera.Zoom != nil {
			r, err := measure(beat.Camera.Zoom.Locator)
			if err != nil {
				return fmt.Errorf("camera.zoom: %w", err)
			}
			dst.ZoomRect = r
		}
		if beat.Camera.Highlight != nil {
			r, err := measure(*beat.Camera.Highlight)
			if err != nil {
				return fmt.Errorf("camera.highlight: %w", err)
			}
			dst.HighlightRect = r
		}
		if beat.Camera.Dim != nil {
			r, err := measure(*beat.Camera.Dim)
			if err != nil {
				return fmt.Errorf("camera.dim: %w", err)
			}
			dst.DimRect = r
		}
	}
	if beat.Callout != nil && beat.Callout.Target != nil {
		r, err := measure(*beat.Callout.Target)
		if err != nil {
			return fmt.Errorf("callout.target: %w", err)
		}
		dst.CalloutRect = r
	}
	return nil
}

// PreviewScene runs setup and every browser beat visibly without recording or TTS.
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
		// Measure the camera and callout targets as record does, so that a bad target fails here.
		if err := s.captureBeatRects(ctx, beat, &BeatCapture{}); err != nil {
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
	return nil
}

// runSetup opens the scene URL and runs the setup actions off camera. A native dialog
// on the first page load fails it, because no dialog action can come before that load.
func (s *Session) runSetup(ctx context.Context, sc *scene.Scene) error {
	if sc.URL != "" {
		s.SetBaseURL(sc.URL)
		if err := s.applyAuth(ctx); err != nil {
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
