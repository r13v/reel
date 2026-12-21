package scene

import (
	"strings"
	"testing"
	"time"
)

func TestVideoResolvePresets(t *testing.T) {
	cases := []struct {
		name string
		in   Video
		want ResolvedVideo
	}{
		{
			name: "default_balanced",
			in:   Video{},
			want: ResolvedVideo{
				Preset:         PresetBalanced,
				FPS:            60,
				X264Preset:     "veryfast",
				CRF:            16,
				UseQP:          false,
				BFrames:        8,
				ChunkFrames:    30,
				CaptureQuality: 90,
				AnchorQuality:  92,
				EveryNthFrame:  1,
				PointerStep:    time.Second / 60,
				Review:         true,
			},
		},
		{
			name: "fast",
			in:   Video{Preset: PresetFast},
			want: ResolvedVideo{
				Preset:         PresetFast,
				FPS:            30,
				X264Preset:     "ultrafast",
				CRF:            20,
				UseQP:          true,
				BFrames:        5,
				ChunkFrames:    7,
				CaptureQuality: 86,
				AnchorQuality:  90,
				EveryNthFrame:  2,
				PointerStep:    time.Second / 30,
				Review:         true,
			},
		},
		{
			name: "archival",
			in:   Video{Preset: PresetArchival},
			want: ResolvedVideo{
				Preset:         PresetArchival,
				FPS:            60,
				X264Preset:     "medium",
				CRF:            14,
				UseQP:          false,
				BFrames:        8,
				ChunkFrames:    0,
				CaptureQuality: 93,
				AnchorQuality:  93,
				EveryNthFrame:  1,
				PointerStep:    time.Second / 60,
				Review:         true,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Resolve(); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestVideoMergeAndOverrides(t *testing.T) {
	crf18 := 18
	noRev := false
	base := Video{Preset: PresetArchival, Capture: VideoCapture{Quality: 92}}
	over := Video{Preset: PresetFast, FPS: 25, CRF: &crf18, Review: &noRev}
	got := base.Merge(over).Resolve()
	want := ResolvedVideo{
		Preset:         PresetFast,
		FPS:            25,
		X264Preset:     "ultrafast",
		CRF:            18,
		UseQP:          false,
		BFrames:        4,
		ChunkFrames:    6,
		CaptureQuality: 92,
		AnchorQuality:  92,
		EveryNthFrame:  2,
		PointerStep:    40 * time.Millisecond,
		Review:         false,
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestVideoValidate(t *testing.T) {
	badCRF := 60
	cases := []struct {
		name string
		v    Video
		want string
	}{
		{"preset", Video{Preset: "turbo"}, "video.preset"},
		{"size_small", Video{Size: &Size{Width: 1, Height: 720}}, "video.size"},
		{"size_large", Video{Size: &Size{Width: 5000, Height: 720}}, "video.size"},
		{"fps_high", Video{FPS: 120}, "video.fps"},
		{"fps_neg", Video{FPS: -1}, "video.fps"},
		{"crf_high", Video{CRF: &badCRF}, "video.crf"},
		{"quality", Video{Capture: VideoCapture{Quality: 101}}, "video.capture.quality"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.v.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestVideoOutputSize(t *testing.T) {
	vp := DesktopViewport
	cases := []struct {
		name  string
		size  *Size
		wantW int
		wantH int
	}{
		{"default", nil, 1920, 1080},
		{"720p", &Size{Width: 1280, Height: 720}, 1280, 720},
		{"playwright", &Size{Width: 800, Height: 450}, 800, 450},
		{"square_box_keeps_aspect", &Size{Width: 800, Height: 800}, 800, 450},
		{"no_upscale", &Size{Width: 3840, Height: 2160}, 1920, 1080},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := (Video{Size: tc.size}).Resolve().OutputSize(vp)
			if w != tc.wantW || h != tc.wantH {
				t.Fatalf("got %dx%d, want %dx%d", w, h, tc.wantW, tc.wantH)
			}
		})
	}
}
