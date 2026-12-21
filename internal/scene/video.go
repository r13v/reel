package scene

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	PresetFast     = "fast"
	PresetBalanced = "balanced"
	PresetArchival = "archival"
)

type Video struct {
	Preset  string       `yaml:"preset,omitempty"`
	Size    *Size        `yaml:"size,omitempty"`
	FPS     int          `yaml:"fps,omitempty"`
	CRF     *int         `yaml:"crf,omitempty"`
	Review  *bool        `yaml:"review,omitempty"`
	Capture VideoCapture `yaml:"capture,omitempty"`
}

type VideoCapture struct {
	Quality int `yaml:"quality,omitempty"`
}

type ResolvedVideo struct {
	Preset         string
	Size           *Size
	FPS            int
	X264Preset     string
	CRF            int
	UseQP          bool
	BFrames        int
	ChunkFrames    int64
	CaptureQuality int
	AnchorQuality  int
	EveryNthFrame  int64
	PointerStep    time.Duration
	Review         bool
}

func (v Video) IsZero() bool {
	return v.Preset == "" && v.Size == nil && v.FPS == 0 && v.CRF == nil && v.Review == nil && v.Capture.Quality == 0
}

func (v Video) Trimmed() Video {
	out := v
	out.Preset = strings.ToLower(strings.TrimSpace(v.Preset))
	return out
}

func (v Video) Merge(override Video) Video {
	out := v
	if override.Preset != "" {
		out.Preset = override.Preset
	}
	if override.Size != nil {
		sz := *override.Size
		out.Size = &sz
	}
	if override.FPS != 0 {
		out.FPS = override.FPS
	}
	if override.CRF != nil {
		c := *override.CRF
		out.CRF = &c
	}
	if override.Review != nil {
		r := *override.Review
		out.Review = &r
	}
	if override.Capture.Quality != 0 {
		out.Capture.Quality = override.Capture.Quality
	}
	return out
}

func (v Video) Validate() error {
	trimmed := v.Trimmed()
	switch trimmed.Preset {
	case "", PresetFast, PresetBalanced, PresetArchival:
	default:
		return fmt.Errorf("video.preset: unknown preset %q (expected fast, balanced, or archival)", v.Preset)
	}
	if trimmed.Size != nil {
		if trimmed.Size.Width < 2 || trimmed.Size.Height < 2 || trimmed.Size.Width > 3840 || trimmed.Size.Height > 3840 {
			return fmt.Errorf("video.size: width and height must be from 2 to 3840, got %dx%d", trimmed.Size.Width, trimmed.Size.Height)
		}
	}
	if trimmed.FPS < 0 || trimmed.FPS > 60 {
		return fmt.Errorf("video.fps: must be from 1 to 60, got %d", trimmed.FPS)
	}
	if trimmed.CRF != nil && (*trimmed.CRF < 0 || *trimmed.CRF > 51) {
		return fmt.Errorf("video.crf: must be from 0 to 51, got %d", *trimmed.CRF)
	}
	if trimmed.Capture.Quality < 0 || trimmed.Capture.Quality > 100 {
		return fmt.Errorf("video.capture.quality: must be from 1 to 100, got %d", trimmed.Capture.Quality)
	}
	return nil
}

func (v Video) Resolve() ResolvedVideo {
	trimmed := v.Trimmed()
	preset := trimmed.Preset
	if preset == "" {
		preset = PresetBalanced
	}

	rv := ResolvedVideo{
		Preset: preset,
		Review: true,
	}

	switch preset {
	case PresetFast:
		rv.FPS = 30
		rv.X264Preset = "ultrafast"
		rv.CRF = 20
		rv.UseQP = true
		rv.CaptureQuality = 86
		rv.AnchorQuality = 90
	case PresetArchival:
		rv.FPS = 60
		rv.X264Preset = "medium"
		rv.CRF = 14
		rv.UseQP = false
		rv.CaptureQuality = 93
		rv.AnchorQuality = 93
	default:
		rv.Preset = PresetBalanced
		rv.FPS = 60
		rv.X264Preset = "veryfast"
		rv.CRF = 16
		rv.UseQP = false
		rv.CaptureQuality = 90
		rv.AnchorQuality = 92
	}

	if trimmed.Size != nil {
		sz := *trimmed.Size
		rv.Size = &sz
	}
	if trimmed.FPS > 0 {
		rv.FPS = trimmed.FPS
	}
	if trimmed.CRF != nil {
		rv.CRF = *trimmed.CRF
		rv.UseQP = false
	}
	if trimmed.Capture.Quality > 0 {
		rv.CaptureQuality = trimmed.Capture.Quality
		rv.AnchorQuality = max(trimmed.Capture.Quality, 90)
	}
	if trimmed.Review != nil {
		rv.Review = *trimmed.Review
	}

	if rv.FPS >= 45 {
		rv.BFrames = 8
	} else {
		rv.BFrames = min(8, max(2, rv.FPS/6))
	}
	switch rv.Preset {
	case PresetArchival:
		rv.ChunkFrames = 0
	case PresetBalanced:
		rv.ChunkFrames = int64(max(rv.BFrames+2, rv.FPS/2))
	default:
		rv.ChunkFrames = int64(rv.BFrames + 2)
	}
	rv.EveryNthFrame = max(int64(1), int64(60/rv.FPS))
	rv.PointerStep = max(16*time.Millisecond, time.Second/time.Duration(rv.FPS))

	return rv
}

func (rv ResolvedVideo) OutputSize(vp Viewport) (int, int) {
	srcW, srcH := vp.VideoSize()
	if rv.Size == nil {
		return srcW, srcH
	}
	scale := min(float64(rv.Size.Width)/float64(srcW), float64(rv.Size.Height)/float64(srcH))
	if scale >= 1 {
		return srcW, srcH
	}
	w := max(2, int(math.Round(float64(srcW)*scale))&^1)
	h := max(2, int(math.Round(float64(srcH)*scale))&^1)
	return w, h
}
