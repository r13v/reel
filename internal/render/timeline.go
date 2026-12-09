package render

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/scene"
)

const RenderFPS = 60

// BeatInput bundles all synthesized and captured assets for a single scene beat.
type BeatInput struct {
	Index              int
	Beat               scene.Beat
	AudioPath          string
	AudioDuration      time.Duration
	Capture            browser.BeatCapture
	SlidePath          string
	CameraOverlayPath  string
	CalloutOverlayPath string
}

// BeatTiming describes a beat's exact placement on the rendered timeline.
type BeatTiming struct {
	Index           int           `json:"index"`
	Frames          int64         `json:"frames"`
	Start           time.Duration `json:"start_ns"`
	End             time.Duration `json:"end_ns"`
	Duration        time.Duration `json:"duration_ns"`
	AudioStart      time.Duration `json:"audio_start_ns"`
	AudioDuration   time.Duration `json:"audio_duration_ns"`
	CaptureDuration time.Duration `json:"capture_duration_ns"`
	Drift           time.Duration `json:"drift_ns"`
	Chapter         string        `json:"chapter,omitempty"`
	Say             string        `json:"say,omitempty"`
	IsSlide         bool          `json:"is_slide"`
}

// ChapterSpan defines one MP4 chapter interval.
type ChapterSpan struct {
	Title string        `json:"title"`
	Start time.Duration `json:"start_ns"`
	End   time.Duration `json:"end_ns"`
}

// Timeline is the master beat and chapter schedule for rendering, subtitles, and review.
type Timeline struct {
	Beats         []BeatTiming  `json:"beats"`
	Chapters      []ChapterSpan `json:"chapters"`
	TotalFrames   int64         `json:"total_frames"`
	TotalDuration time.Duration `json:"total_duration_ns"`
}

func frameDuration(frames int64) time.Duration {
	return time.Duration(math.Round(float64(frames) * float64(time.Second) / float64(RenderFPS)))
}

// BuildTimeline computes exact 60fps frame-quantized beat boundaries, narration alignment, and chapter spans.
func BuildTimeline(inputs []BeatInput) (Timeline, error) {
	if len(inputs) == 0 {
		return Timeline{}, fmt.Errorf("cannot build timeline for 0 beats")
	}

	tl := Timeline{
		Beats: make([]BeatTiming, len(inputs)),
	}

	var frameCursor int64
	for i, in := range inputs {
		var rawDur time.Duration
		spoken := strings.TrimSpace(in.Beat.Say) != ""
		if spoken && in.AudioDuration <= 0 {
			return Timeline{}, fmt.Errorf("beat[%d] has narration text but zero audio duration", i)
		}

		if in.Beat.IsSlide() {
			if spoken {
				rawDur = in.AudioDuration
			}
			if in.Beat.Duration != nil && in.Beat.Duration.Duration > rawDur {
				rawDur = in.Beat.Duration.Duration
			}
		} else {
			rawDur = in.Capture.ActualDuration
			if spoken && in.AudioDuration > rawDur {
				rawDur = in.AudioDuration
			}
			if in.Beat.Duration != nil && in.Beat.Duration.Duration > rawDur {
				rawDur = in.Beat.Duration.Duration
			}
		}
		if rawDur <= 0 {
			return Timeline{}, fmt.Errorf("beat[%d] resolved to non-positive duration %v", i, rawDur)
		}

		// Quantize up to an exact 60fps frame count so video, audio, and chapters never accumulate drift.
		frames := max(int64(math.Ceil(rawDur.Seconds()*float64(RenderFPS))), 1)
		start := frameDuration(frameCursor)
		end := frameDuration(frameCursor + frames)
		dur := end - start

		var drift time.Duration
		if spoken {
			drift = dur - in.AudioDuration
		}

		tl.Beats[i] = BeatTiming{
			Index:           i,
			Frames:          frames,
			Start:           start,
			End:             end,
			Duration:        dur,
			AudioStart:      start,
			AudioDuration:   in.AudioDuration,
			CaptureDuration: in.Capture.ActualDuration,
			Drift:           drift,
			Chapter:         strings.TrimSpace(in.Beat.Chapter),
			Say:             strings.TrimSpace(in.Beat.Say),
			IsSlide:         in.Beat.IsSlide(),
		}
		frameCursor += frames
	}
	tl.TotalFrames = frameCursor
	tl.TotalDuration = frameDuration(frameCursor)

	for _, b := range tl.Beats {
		if b.Chapter == "" {
			continue
		}
		if len(tl.Chapters) > 0 {
			tl.Chapters[len(tl.Chapters)-1].End = b.Start
		}
		tl.Chapters = append(tl.Chapters, ChapterSpan{
			Title: b.Chapter,
			Start: b.Start,
			End:   tl.TotalDuration,
		})
	}

	return tl, nil
}
