package review

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/render"
)

type Interval struct {
	StartSec    float64 `json:"start_sec"`
	EndSec      float64 `json:"end_sec"`
	DurationSec float64 `json:"duration_sec"`
}

type LoudnessReport struct {
	TargetLUFS     float64 `json:"target_lufs"`
	IntegratedLUFS string  `json:"integrated_lufs"`
	TruePeakDBTP   string  `json:"true_peak_dbtp"`
	LRA            string  `json:"lra"`
}

type ChapterReport struct {
	Title    string  `json:"title"`
	StartSec float64 `json:"start_sec"`
}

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
	Actions      []ActionReport  `json:"actions,omitempty"`
	ContactSheet string          `json:"contact_sheet"`
	Warnings     []string        `json:"warnings,omitempty"`
}

func Clean(reviewDir string) error {
	frameDirs := []string{filepath.Join(reviewDir, "beats"), filepath.Join(reviewDir, "actions")}
	var stale []string
	for _, dir := range frameDirs {
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("list old review frames: %w", err)
		}
		for _, e := range entries {
			if ok, _ := filepath.Match("beat_*.png", e.Name()); ok {
				stale = append(stale, filepath.Join(dir, e.Name()))
			}
		}
	}
	for _, name := range []string{"report.md", "report.json", "sheet.png"} {
		stale = append(stale, filepath.Join(reviewDir, name))
	}
	for _, p := range stale {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove old review: %w", err)
		}
	}
	for _, dir := range append(frameDirs, reviewDir) {
		_ = os.Remove(dir)
	}
	return nil
}

func Generate(ctx context.Context, videoPath string, tl render.Timeline, warnings []string, reviewDir string) (*Report, error) {
	if err := Clean(reviewDir); err != nil {
		return nil, err
	}
	beatsDir := filepath.Join(reviewDir, "beats")
	if err := os.MkdirAll(beatsDir, 0o750); err != nil {
		return nil, fmt.Errorf("create review dir %s: %w", reviewDir, err)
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

	targets, thumbPaths := buildBeatTargets(tl, rep, reviewDir)
	uniqueTS, inlineSheet := planFrameExtraction(targets)
	sheetPath := filepath.Join(reviewDir, "sheet.png")

	tmpDir, err := os.MkdirTemp(beatsDir, ".extract-*")
	if err != nil {
		return nil, fmt.Errorf("create review extract dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	rawRes, err := runSinglePassReview(ctx, videoPath, probe.Audio != nil, uniqueTS, tmpDir, sheetPath, inlineSheet)
	if err != nil {
		return nil, err
	}

	if err := applyAnalysis(rep, rawRes, probe.Audio != nil); err != nil {
		return nil, err
	}
	exact, err := placeExtractedFrames(targets, uniqueTS, tmpDir)
	if err != nil {
		return nil, err
	}
	if !inlineSheet || !exact {
		if err := buildContactSheet(ctx, thumbPaths, sheetPath); err != nil {
			return nil, fmt.Errorf("build contact sheet: %w", err)
		}
	}

	rep.Actions, err = buildActionStrips(ctx, videoPath, tl, reviewDir)
	if err != nil {
		return nil, err
	}

	rep.Warnings = warnings
	return rep, writeReportFiles(reviewDir, rep)
}

type frameTarget struct {
	ts   float64
	path string
}

func buildBeatTargets(tl render.Timeline, rep *Report, reviewDir string) ([]frameTarget, []string) {
	var targets []frameTarget
	var thumbPaths []string
	maxTS := max(0.0, rep.DurationSec-0.18)

	for _, b := range tl.Beats {
		startTS := min(b.Start.Seconds()+0.05, maxTS)
		midTS := min(b.Start.Seconds()+b.Duration.Seconds()*0.6, maxTS)

		startRel := filepath.Join("beats", fmt.Sprintf("beat_%02d_start.png", b.Index))
		midRel := filepath.Join("beats", fmt.Sprintf("beat_%02d_mid.png", b.Index))
		startAbs := filepath.Join(reviewDir, startRel)
		midAbs := filepath.Join(reviewDir, midRel)

		targets = append(targets,
			frameTarget{ts: round3(startTS), path: startAbs},
			frameTarget{ts: round3(midTS), path: midAbs},
		)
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
	return targets, thumbPaths
}

func planFrameExtraction(targets []frameTarget) ([]float64, bool) {
	uniqueTS := make([]float64, 0, len(targets))
	seen := make(map[float64]bool, len(targets))
	strictlyIncreasing := true
	for i, t := range targets {
		if i > 0 && t.ts <= targets[i-1].ts {
			strictlyIncreasing = false
		}
		if !seen[t.ts] {
			seen[t.ts] = true
			uniqueTS = append(uniqueTS, t.ts)
		}
	}
	slices.Sort(uniqueTS)
	return uniqueTS, len(targets) > 0 && strictlyIncreasing && len(uniqueTS) == len(targets)
}

func applyAnalysis(rep *Report, rawRes ff.RawResult, hasAudio bool) error {
	if hasAudio {
		pcm, err := extractWAVData(rawRes.Stdout)
		if err != nil {
			return fmt.Errorf("review loudness PCM decode: %w", err)
		}
		stats := ff.MeasureLoudnessPCM48kStereo(pcm).FormatStats()
		rep.Loudness = LoudnessReport{
			TargetLUFS:     -16.0,
			IntegratedLUFS: stats.InputI,
			TruePeakDBTP:   stats.InputTP,
			LRA:            stats.InputLRA,
		}
		rep.Silences = detectSilencesPCM48kStereo(pcm)
	}
	rep.Freezes = parseFreezes(rawRes.Stderr, rep.DurationSec)
	return nil
}

func detectSilencesPCM48kStereo(pcm []byte) []Interval {
	const (
		sampleRate = 48000
		minFrames  = 72000
		thresh     = 184
	)
	totalFrames := len(pcm) / 4
	var out []Interval
	inSilence := false
	startFrame := 0

	flush := func(endFrame int) {
		if !inSilence {
			return
		}
		if durFrames := endFrame - startFrame; durFrames >= minFrames {
			out = append(out, Interval{
				StartSec:    round3(float64(startFrame) / sampleRate),
				EndSec:      round3(float64(endFrame) / sampleRate),
				DurationSec: round3(float64(durFrames) / sampleRate),
			})
		}
		inSilence = false
	}

	for i := range totalFrames {
		off := i * 4
		l := int(int16(binary.LittleEndian.Uint16(pcm[off : off+2])))   //nolint:gosec // G115: PCM s16le bit reinterpretation
		r := int(int16(binary.LittleEndian.Uint16(pcm[off+2 : off+4]))) //nolint:gosec // G115: PCM s16le bit reinterpretation
		if l < 0 {
			l = -l
		}
		if r < 0 {
			r = -r
		}
		if l <= thresh && r <= thresh {
			if !inSilence {
				inSilence = true
				startFrame = i
			}
		} else {
			flush(i)
		}
	}
	flush(totalFrames)
	return out
}

func extractWAVData(raw []byte) ([]byte, error) {
	if len(raw) < 12 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, fmt.Errorf("unexpected WAV stream header (%d bytes)", len(raw))
	}
	off := 12
	for off+8 <= len(raw) {
		id := string(raw[off : off+4])
		size := int(binary.LittleEndian.Uint32(raw[off+4 : off+8]))
		off += 8
		if id == "data" {
			if size > 0 && off+size <= len(raw) {
				return raw[off : off+size], nil
			}
			return raw[off:], nil
		}
		if size < 0 || off+size > len(raw) {
			break
		}
		off += size
		if size%2 == 1 {
			off++
		}
	}
	return nil, fmt.Errorf("WAV stream missing data chunk")
}

func placeExtractedFrames(targets []frameTarget, uniqueTS []float64, tmpDir string) (bool, error) {
	files, err := filepath.Glob(filepath.Join(tmpDir, "frame_*.png"))
	if err != nil {
		return false, err
	}
	slices.Sort(files)
	if len(targets) == 0 {
		return true, nil
	}
	if len(files) == 0 {
		return false, fmt.Errorf("review extracted 0 beat frames")
	}

	exact := len(files) == len(uniqueTS)
	tsToFile := make(map[float64]string, len(uniqueTS))
	for i, ts := range uniqueTS {
		idx := min(i, len(files)-1)
		tsToFile[ts] = files[idx]
	}

	moved := make(map[string]string, len(files))
	for _, t := range targets {
		src := tsToFile[t.ts]
		if dst, ok := moved[src]; ok {
			raw, err := os.ReadFile(dst)
			if err != nil {
				return false, fmt.Errorf("duplicate beat frame %s: %w", dst, err)
			}
			//nolint:gosec // G703: t.path is constructed from reviewDir and beat index
			if err := os.WriteFile(t.path, raw, 0o600); err != nil {
				return false, fmt.Errorf("write duplicate beat frame %s: %w", t.path, err)
			}
			continue
		}
		if err := os.Rename(src, t.path); err != nil {
			return false, fmt.Errorf("move extracted frame to %s: %w", t.path, err)
		}
		moved[src] = t.path
	}
	return exact, nil
}

func writeReportFiles(reviewDir string, rep *Report) error {
	jsonBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "report.json"), jsonBytes, 0o600); err != nil {
		return fmt.Errorf("write report.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "report.md"), []byte(formatMarkdown(rep)), 0o600); err != nil {
		return fmt.Errorf("write report.md: %w", err)
	}
	return nil
}

func runSinglePassReview(ctx context.Context, videoPath string, hasAudio bool, uniqueTS []float64, tmpDir, sheetPath string, inlineSheet bool) (ff.RawResult, error) {
	var filters []string
	if len(uniqueTS) > 0 {
		parts := make([]string, len(uniqueTS))
		for i, ts := range uniqueTS {
			parts[i] = fmt.Sprintf("(gte(t,%.3f)*(isnan(prev_t)+lt(prev_t,%.3f)))", ts, ts)
		}
		selExpr := strings.Join(parts, "+")
		filters = append(filters,
			"[0:v]split=2[vfrz][vsel]",
			"[vfrz]freezedetect=n=0.003:d=4[vfo]",
		)
		if inlineSheet {
			cols := min(4, len(uniqueTS))
			rows := (len(uniqueTS) + cols - 1) / cols
			filters = append(filters,
				fmt.Sprintf("[vsel]select='%s',setpts=N/TB,split=2[vpng][vsht]", selExpr),
				fmt.Sprintf("[vsht]scale=-2:360:flags=bilinear,tile=%dx%d:padding=8:margin=8:color=0x111518[vsheet]", cols, rows),
			)
		} else {
			filters = append(filters, fmt.Sprintf("[vsel]select='%s',setpts=N/TB[vpng]", selExpr))
		}
	} else {
		filters = append(filters, "[0:v]freezedetect=n=0.003:d=4[vfo]")
	}

	args := []string{
		"-y", "-hide_banner", "-nostats",
		"-threads", "1", "-filter_threads", "1", "-filter_complex_threads", "1",
		"-flags2", "fast",
		"-skip_frame", "noref",
		"-i", videoPath,
		"-filter_complex", strings.Join(filters, ";"),
		"-map", "[vfo]",
		"-f", "null", "-",
	}
	if hasAudio {
		args = append(args,
			"-map", "0:a",
			"-c:a", "pcm_s16le", "-ar", "48000", "-ac", "2",
			"-f", "wav", "pipe:1",
		)
	}

	if len(uniqueTS) > 0 {
		args = append(args,
			"-map", "[vpng]",
			"-fps_mode", "passthrough",
			"-c:v", "png", "-threads", "1", "-compression_level", "1", "-pred", "none",
			filepath.Join(tmpDir, "frame_%04d.png"),
		)
	}
	if inlineSheet {
		args = append(args,
			"-map", "[vsheet]",
			"-frames:v", "1",
			"-update", "1",
			"-c:v", "png", "-threads", "1", "-compression_level", "1", "-pred", "none",
			sheetPath,
		)
	}

	res, err := ff.RunRaw(ctx, args...)
	if err != nil {
		return ff.RawResult{}, fmt.Errorf("review analysis: %w", err)
	}
	return res, nil
}

var (
	silenceStartRe = regexp.MustCompile(`silence_start:\s*([0-9.]+)`)
	silenceEndRe   = regexp.MustCompile(`silence_end:\s*([0-9.]+)\s*\|\s*silence_duration:\s*([0-9.]+)`)
	freezeStartRe  = regexp.MustCompile(`freeze_start:\s*([0-9.]+)`)
	freezeEndRe    = regexp.MustCompile(`freeze_end:\s*([0-9.]+)`)
	freezeDurRe    = regexp.MustCompile(`freeze_duration:\s*([0-9.]+)`)
)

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
	vf := fmt.Sprintf("scale=-2:360:flags=bilinear,tile=%dx%d:padding=8:margin=8:color=0x111518", cols, rows)

	_, err := ff.Run(ctx,
		"-y", "-loglevel", "error",
		"-threads", "1", "-filter_threads", "1",
		"-f", "concat", "-safe", "0", "-i", tmpList,
		"-vf", vf,
		"-frames:v", "1",
		"-update", "1",
		"-c:v", "png", "-compression_level", "1", "-pred", "none",
		outPath,
	)
	return err
}

func formatMarkdown(r *Report) string {
	var b strings.Builder
	b.WriteString("# Reel Review Report\n\n")
	if len(r.Warnings) > 0 {
		b.WriteString("## Warnings\n\n")
		for _, w := range r.Warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
		b.WriteString("\n")
	}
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
	b.WriteString("\n")
	formatActions(&b, r.Actions)
	return b.String()
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
func round1(v float64) float64 { return math.Round(v*10) / 10 }
