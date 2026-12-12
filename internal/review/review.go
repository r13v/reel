package review

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/render"
)

// Interval represents a detected silence or static-frame segment.
type Interval struct {
	StartSec    float64 `json:"start_sec"`
	EndSec      float64 `json:"end_sec"`
	DurationSec float64 `json:"duration_sec"`
}

// LoudnessReport summarizes EBU R128 loudness measured on the final MP4.
type LoudnessReport struct {
	TargetLUFS     float64 `json:"target_lufs"`
	IntegratedLUFS string  `json:"integrated_lufs"`
	TruePeakDBTP   string  `json:"true_peak_dbtp"`
	LRA            string  `json:"lra"`
}

// ChapterReport describes a chapter found in the final MP4.
type ChapterReport struct {
	Title    string  `json:"title"`
	StartSec float64 `json:"start_sec"`
}

// BeatAlignment compares each beat's video span against its narration line.
type BeatAlignment struct {
	Index             int     `json:"index"`
	Chapter           string  `json:"chapter,omitempty"`
	Say               string  `json:"say,omitempty"`
	StartSec          float64 `json:"start_sec"`
	EndSec            float64 `json:"end_sec"`
	DurationSec       float64 `json:"duration_sec"`
	NarrationStartSec float64 `json:"narration_start_sec"`
	AudioDurationSec  float64 `json:"audio_duration_sec"`
	DriftMS           float64 `json:"drift_ms"`
	StartFrame        string  `json:"start_frame"`
	MidFrame          string  `json:"mid_frame"`
}

// Report contains every diagnostic metric written to out/review/.
type Report struct {
	VideoPath    string          `json:"video_path"`
	DurationSec  float64         `json:"duration_sec"`
	Width        uint16          `json:"width"`
	Height       uint16          `json:"height"`
	SAR          string          `json:"sar"`
	VideoCodec   string          `json:"video_codec"`
	AudioCodec   string          `json:"audio_codec"`
	ColorBT709   bool            `json:"color_bt709"`
	FPS          float64         `json:"fps"`
	Frames       uint32          `json:"frames"`
	Chapters     []ChapterReport `json:"chapters"`
	Loudness     LoudnessReport  `json:"loudness"`
	Silences     []Interval      `json:"silences"`
	Freezes      []Interval      `json:"freezes"`
	Beats        []BeatAlignment `json:"beats"`
	ContactSheet string          `json:"contact_sheet"`
}

// Generate inspects videoPath, extracts beat boundary frames + contact sheet, and writes report.md and report.json.
func Generate(ctx context.Context, videoPath string, tl render.Timeline, reviewDir string) (*Report, error) {
	beatsDir := filepath.Join(reviewDir, "beats")
	if err := os.MkdirAll(beatsDir, 0o750); err != nil {
		return nil, fmt.Errorf("create review dir %s: %w", reviewDir, err)
	}
	if stale, err := filepath.Glob(filepath.Join(beatsDir, "beat_*.png")); err == nil {
		for _, p := range stale {
			_ = os.Remove(p)
		}
	}

	probe, err := ff.Probe(videoPath)
	if err != nil {
		return nil, fmt.Errorf("probe final video: %w", err)
	}
	if probe.Video == nil {
		return nil, fmt.Errorf("final video %s has no video track", videoPath)
	}

	rep := &Report{
		VideoPath:    videoPath,
		DurationSec:  probe.Duration.Seconds(),
		Width:        probe.Video.Width,
		Height:       probe.Video.Height,
		SAR:          fmt.Sprintf("%d:%d", probe.Video.SARNum, probe.Video.SARDen),
		VideoCodec:   probe.Video.Codec,
		ColorBT709:   probe.Video.IsBT709(),
		FPS:          math.Round(probe.Video.FPS*100) / 100,
		Frames:       probe.Video.Frames,
		Loudness:     LoudnessReport{TargetLUFS: -16.0},
		ContactSheet: "sheet.png",
	}
	if probe.Audio != nil {
		rep.AudioCodec = probe.Audio.Codec
	}
	for _, ch := range probe.Chapters {
		rep.Chapters = append(rep.Chapters, ChapterReport{
			Title:    ch.Title,
			StartSec: ch.Start.Seconds(),
		})
	}

	if probe.Audio != nil {
		loud, err := measureLoudness(ctx, videoPath)
		if err != nil {
			return nil, err
		}
		rep.Loudness = loud

		silences, err := detectSilences(ctx, videoPath, rep.DurationSec)
		if err != nil {
			return nil, err
		}
		rep.Silences = silences
	}

	freezes, err := detectFreezes(ctx, videoPath, rep.DurationSec)
	if err != nil {
		return nil, err
	}
	rep.Freezes = freezes

	var thumbPaths []string
	maxTS := max(0.0, rep.DurationSec-0.05)

	for _, b := range tl.Beats {
		startTS := min(b.Start.Seconds()+0.05, maxTS)
		midTS := min(b.Start.Seconds()+b.Duration.Seconds()*0.6, maxTS)

		startRel := filepath.Join("beats", fmt.Sprintf("beat_%02d_start.png", b.Index))
		midRel := filepath.Join("beats", fmt.Sprintf("beat_%02d_mid.png", b.Index))
		startAbs := filepath.Join(reviewDir, startRel)
		midAbs := filepath.Join(reviewDir, midRel)

		if err := extractFrame(ctx, videoPath, startTS, startAbs); err != nil {
			return nil, fmt.Errorf("extract beat %d start frame: %w", b.Index, err)
		}
		if err := extractFrame(ctx, videoPath, midTS, midAbs); err != nil {
			return nil, fmt.Errorf("extract beat %d mid frame: %w", b.Index, err)
		}
		thumbPaths = append(thumbPaths, startAbs, midAbs)

		rep.Beats = append(rep.Beats, BeatAlignment{
			Index:             b.Index,
			Chapter:           b.Chapter,
			Say:               b.Say,
			StartSec:          round3(b.Start.Seconds()),
			EndSec:            round3(b.End.Seconds()),
			DurationSec:       round3(b.Duration.Seconds()),
			NarrationStartSec: round3(b.AudioStart.Seconds()),
			AudioDurationSec:  round3(b.AudioDuration.Seconds()),
			DriftMS:           round1(float64(b.Drift.Microseconds()) / 1000.0),
			StartFrame:        startRel,
			MidFrame:          midRel,
		})
	}

	sheetPath := filepath.Join(reviewDir, "sheet.png")
	if err := buildContactSheet(ctx, thumbPaths, sheetPath); err != nil {
		return nil, fmt.Errorf("build contact sheet: %w", err)
	}

	jsonBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "report.json"), jsonBytes, 0o600); err != nil {
		return nil, fmt.Errorf("write report.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "report.md"), []byte(formatMarkdown(rep)), 0o600); err != nil {
		return nil, fmt.Errorf("write report.md: %w", err)
	}

	return rep, nil
}

func measureLoudness(ctx context.Context, videoPath string) (LoudnessReport, error) {
	stats, err := ff.MeasureLoudnorm(ctx, videoPath)
	if err != nil {
		return LoudnessReport{}, fmt.Errorf("review loudnorm measurement: %w", err)
	}
	return LoudnessReport{
		TargetLUFS:     -16.0,
		IntegratedLUFS: stats.InputI,
		TruePeakDBTP:   stats.InputTP,
		LRA:            stats.InputLRA,
	}, nil
}

var (
	silenceStartRe = regexp.MustCompile(`silence_start:\s*([0-9.]+)`)
	silenceEndRe   = regexp.MustCompile(`silence_end:\s*([0-9.]+)\s*\|\s*silence_duration:\s*([0-9.]+)`)
	freezeStartRe  = regexp.MustCompile(`freeze_start:\s*([0-9.]+)`)
	freezeEndRe    = regexp.MustCompile(`freeze_end:\s*([0-9.]+)`)
	freezeDurRe    = regexp.MustCompile(`freeze_duration:\s*([0-9.]+)`)
)

func detectSilences(ctx context.Context, videoPath string, totalDurSec float64) ([]Interval, error) {
	res, err := ff.Run(ctx,
		"-hide_banner", "-nostats",
		"-i", videoPath,
		"-vn",
		"-af", "silencedetect=n=-45dB:d=1.5",
		"-f", "null", "-",
	)
	if err != nil {
		return nil, fmt.Errorf("review silencedetect: %w", err)
	}
	return parseSilences(res.Stderr, totalDurSec), nil
}

func parseSilences(stderr string, totalDurSec float64) []Interval {
	var out []Interval
	var curStart *float64
	for _, line := range strings.Split(stderr, "\n") {
		if m := silenceStartRe.FindStringSubmatch(line); len(m) == 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				curStart = &v
			}
		} else if m := silenceEndRe.FindStringSubmatch(line); len(m) == 3 {
			end, err1 := strconv.ParseFloat(m[1], 64)
			dur, err2 := strconv.ParseFloat(m[2], 64)
			if err1 == nil && err2 == nil {
				start := end - dur
				if curStart != nil {
					start = *curStart
				}
				out = append(out, Interval{
					StartSec:    round3(start),
					EndSec:      round3(end),
					DurationSec: round3(dur),
				})
				curStart = nil
			}
		}
	}
	if curStart != nil && totalDurSec > *curStart {
		out = append(out, Interval{
			StartSec:    round3(*curStart),
			EndSec:      round3(totalDurSec),
			DurationSec: round3(totalDurSec - *curStart),
		})
	}
	return out
}

func detectFreezes(ctx context.Context, videoPath string, totalDurSec float64) ([]Interval, error) {
	res, err := ff.Run(ctx,
		"-hide_banner", "-nostats",
		"-i", videoPath,
		"-an",
		"-vf", "freezedetect=n=0.003:d=4",
		"-f", "null", "-",
	)
	if err != nil {
		return nil, fmt.Errorf("review freezedetect: %w", err)
	}
	return parseFreezes(res.Stderr, totalDurSec), nil
}

func parseFreezes(stderr string, totalDurSec float64) []Interval {
	var out []Interval
	var curStart *float64
	var curEnd *float64
	for _, line := range strings.Split(stderr, "\n") {
		if m := freezeStartRe.FindStringSubmatch(line); len(m) == 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				curStart = &v
				curEnd = nil
			}
		}
		if m := freezeEndRe.FindStringSubmatch(line); len(m) == 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				curEnd = &v
			}
		}
		if m := freezeDurRe.FindStringSubmatch(line); len(m) == 2 {
			if dur, err := strconv.ParseFloat(m[1], 64); err == nil && curStart != nil {
				end := *curStart + dur
				if curEnd != nil {
					end = *curEnd
				}
				out = append(out, Interval{
					StartSec:    round3(*curStart),
					EndSec:      round3(end),
					DurationSec: round3(dur),
				})
				curStart = nil
				curEnd = nil
			}
		}
	}
	if curStart != nil && totalDurSec-*curStart >= 4.0 {
		out = append(out, Interval{
			StartSec:    round3(*curStart),
			EndSec:      round3(totalDurSec),
			DurationSec: round3(totalDurSec - *curStart),
		})
	}
	return out
}

func extractFrame(ctx context.Context, videoPath string, tsSec float64, outPath string) error {
	_, err := ff.Run(ctx,
		"-y", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", tsSec),
		"-i", videoPath,
		"-frames:v", "1",
		"-update", "1",
		outPath,
	)
	return err
}

func buildContactSheet(ctx context.Context, frames []string, outPath string) error {
	if len(frames) == 0 {
		return fmt.Errorf("no frames to tile into contact sheet")
	}
	tmpList := outPath + ".list.txt"
	defer os.Remove(tmpList)

	var b strings.Builder
	for _, p := range frames {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "file '%s'\n", strings.ReplaceAll(abs, "'", "'\\''"))
	}
	if err := os.WriteFile(tmpList, []byte(b.String()), 0o600); err != nil {
		return err
	}

	cols := min(4, len(frames))
	rows := (len(frames) + cols - 1) / cols
	// Each tile is 360 pixels high and keeps the aspect of the video, which can be portrait.
	vf := fmt.Sprintf("scale=-2:360:flags=lanczos,tile=%dx%d:padding=8:margin=8:color=0x111518", cols, rows)

	_, err := ff.Run(ctx,
		"-y", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", tmpList,
		"-vf", vf,
		"-frames:v", "1",
		"-update", "1",
		outPath,
	)
	return err
}

func formatMarkdown(r *Report) string {
	var b strings.Builder
	b.WriteString("# Reel Review Report\n\n")
	b.WriteString("## Media\n\n")
	fmt.Fprintf(&b, "- **Duration**: %.2fs\n", r.DurationSec)
	fmt.Fprintf(&b, "- **Resolution**: %dx%d (SAR %s)\n", r.Width, r.Height, r.SAR)
	fmt.Fprintf(&b, "- **Codecs**: video=`%s`, audio=`%s`\n", r.VideoCodec, r.AudioCodec)
	fmt.Fprintf(&b, "- **Color**: BT.709=`%v`\n", r.ColorBT709)
	fmt.Fprintf(&b, "- **Frame rate**: %.2f fps (%d frames)\n", r.FPS, r.Frames)
	fmt.Fprintf(&b, "- **Contact sheet**: `%s`\n\n", r.ContactSheet)

	b.WriteString("## Loudness (target loudnorm I=-16 LUFS)\n\n")
	fmt.Fprintf(&b, "- **Integrated (I)**: `%s LUFS`\n", r.Loudness.IntegratedLUFS)
	fmt.Fprintf(&b, "- **True Peak (TP)**: `%s dBTP`\n", r.Loudness.TruePeakDBTP)
	fmt.Fprintf(&b, "- **Loudness Range (LRA)**: `%s LU`\n\n", r.Loudness.LRA)

	b.WriteString("## Static Segments (> 4s)\n\n")
	if len(r.Freezes) == 0 {
		b.WriteString("- None detected.\n\n")
	} else {
		for _, f := range r.Freezes {
			fmt.Fprintf(&b, "- `%.2fs` – `%.2fs` (%.2fs)\n", f.StartSec, f.EndSec, f.DurationSec)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Silence Segments (>= 1.5s, <= -45 dB)\n\n")
	if len(r.Silences) == 0 {
		b.WriteString("- None detected.\n\n")
	} else {
		for _, s := range r.Silences {
			fmt.Fprintf(&b, "- `%.2fs` – `%.2fs` (%.2fs)\n", s.StartSec, s.EndSec, s.DurationSec)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Chapters\n\n")
	if len(r.Chapters) == 0 {
		b.WriteString("- None.\n\n")
	} else {
		for _, ch := range r.Chapters {
			fmt.Fprintf(&b, "- `%.2fs` — %s\n", ch.StartSec, ch.Title)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Beat Alignment\n\n")
	b.WriteString("| Beat | Chapter | Video Span | Narration Audio | Drift | Frames |\n")
	b.WriteString("|---|---|---|---|---|---|\n")
	for _, bt := range r.Beats {
		ch := bt.Chapter
		if ch == "" {
			ch = "—"
		}
		fmt.Fprintf(&b, "| %d | %s | %.2fs–%.2fs (%.2fs) | %.2fs | %+.0fms | `%s`, `%s` |\n",
			bt.Index, ch, bt.StartSec, bt.EndSec, bt.DurationSec, bt.AudioDurationSec, bt.DriftMS, bt.StartFrame, bt.MidFrame)
	}
	return b.String()
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
func round1(v float64) float64 { return math.Round(v*10) / 10 }
