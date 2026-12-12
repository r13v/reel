package render

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/scene"
)

const renderCacheVersion = "reel-render-v3"

// Options controls output and cache directories for rendering.
type Options struct {
	OutDir   string
	CacheDir string
	Title    string
	Theme    scene.Theme
	// Viewport is the device of the scene. The zero value is scene.DesktopViewport.
	Viewport scene.Viewport
}

// Result summarizes all artifacts produced by Render.
type Result struct {
	Timeline       Timeline
	VideoPath      string
	SRTPath        string
	VTTPath        string
	TranscriptPath string
	CachedBeats    int
}

// Render builds per-beat video segments (with content-hash caching), applies camera/callout overlays,
// normalizes audio to loudnorm I=-16 (two-pass), muxes chapters into video.mp4, and writes subtitles + transcript.
func Render(ctx context.Context, inputs []BeatInput, opts Options) (*Result, error) {
	if opts.OutDir == "" {
		return nil, fmt.Errorf("render OutDir must not be empty")
	}
	if err := os.MkdirAll(opts.OutDir, 0o750); err != nil {
		return nil, fmt.Errorf("create output dir %s: %w", opts.OutDir, err)
	}

	cacheDir := opts.CacheDir
	if cacheDir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("resolve user cache dir: %w", err)
		}
		cacheDir = filepath.Join(base, "reel", "render")
	}
	if err := os.MkdirAll(cacheDir, 0o750); err != nil {
		return nil, fmt.Errorf("create render cache dir %s: %w", cacheDir, err)
	}

	tl, err := BuildTimeline(inputs)
	if err != nil {
		return nil, err
	}

	workDir, err := os.MkdirTemp("", "reel-render-*")
	if err != nil {
		return nil, fmt.Errorf("create render work dir: %w", err)
	}
	defer os.RemoveAll(workDir)

	videoSegs := make([]string, len(inputs))
	audioSegs := make([]string, len(inputs))
	cachedBeats := 0

	resolvedTheme := scene.DefaultTheme().Merge(opts.Theme.Trimmed())
	vp := opts.Viewport.OrDesktop()
	for i, in := range inputs {
		bt := tl.Beats[i]
		segPath, cached, err := renderBeatVideo(ctx, in, bt.Frames, resolvedTheme, vp, cacheDir, workDir)
		if err != nil {
			return nil, fmt.Errorf("render video beat[%d]: %w", i, err)
		}
		videoSegs[i] = segPath
		if cached {
			cachedBeats++
		}

		audPath, err := renderBeatAudio(ctx, in, bt.Frames, workDir)
		if err != nil {
			return nil, fmt.Errorf("render audio beat[%d]: %w", i, err)
		}
		audioSegs[i] = audPath
	}

	vidListPath := filepath.Join(workDir, "video_concat.txt")
	if err := writeConcatList(vidListPath, videoSegs); err != nil {
		return nil, err
	}
	audListPath := filepath.Join(workDir, "audio_concat.txt")
	if err := writeConcatList(audListPath, audioSegs); err != nil {
		return nil, err
	}

	rawAudioPath := filepath.Join(workDir, "audio_raw.wav")
	if _, err := ff.Run(ctx,
		"-y", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", audListPath,
		"-c:a", "pcm_s16le", "-ar", "48000", "-ac", "2",
		rawAudioPath,
	); err != nil {
		return nil, fmt.Errorf("concat beat audio: %w", err)
	}

	afFilter, err := buildLoudnormFilter(ctx, rawAudioPath)
	if err != nil {
		return nil, err
	}

	videoPath := filepath.Join(opts.OutDir, "video.mp4")
	if err := muxFinalVideo(ctx, vidListPath, rawAudioPath, afFilter, tl, workDir, videoPath); err != nil {
		return nil, err
	}

	srtPath := filepath.Join(opts.OutDir, "video.srt")
	if err := WriteSRT(tl, vp, srtPath); err != nil {
		return nil, fmt.Errorf("write SRT: %w", err)
	}
	vttPath := filepath.Join(opts.OutDir, "video.vtt")
	if err := WriteVTT(tl, vp, vttPath); err != nil {
		return nil, fmt.Errorf("write VTT: %w", err)
	}
	transcriptPath := filepath.Join(opts.OutDir, "transcript.md")
	if err := WriteTranscript(tl, opts.Title, transcriptPath); err != nil {
		return nil, fmt.Errorf("write transcript: %w", err)
	}

	return &Result{
		Timeline:       tl,
		VideoPath:      videoPath,
		SRTPath:        srtPath,
		VTTPath:        vttPath,
		TranscriptPath: transcriptPath,
		CachedBeats:    cachedBeats,
	}, nil
}

func muxFinalVideo(ctx context.Context, vidListPath, rawAudioPath, afFilter string, tl Timeline, workDir, videoPath string) error {
	muxArgs := []string{
		"-y", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", vidListPath,
		"-i", rawAudioPath,
	}

	hasChapters := len(tl.Chapters) > 0
	if hasChapters {
		metaPath := filepath.Join(workDir, "chapters.txt")
		if err := os.WriteFile(metaPath, []byte(FormatFFMetadata(tl)), 0o600); err != nil {
			return fmt.Errorf("write chapters metadata: %w", err)
		}
		muxArgs = append(muxArgs, "-f", "ffmetadata", "-i", metaPath)
	}

	muxArgs = append(muxArgs, "-map", "0:v:0", "-map", "1:a:0")
	if hasChapters {
		muxArgs = append(muxArgs, "-map_metadata", "2", "-map_chapters", "2")
	}
	muxArgs = append(muxArgs,
		"-c:v", "copy",
		"-af", afFilter,
		"-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2",
		"-movflags", "+faststart+write_colr",
		videoPath,
	)

	if _, err := ff.Run(ctx, muxArgs...); err != nil {
		return fmt.Errorf("final MP4 mux: %w", err)
	}
	return nil
}

func renderBeatVideo(ctx context.Context, in BeatInput, frames int64, theme scene.Theme, vp scene.Viewport, cacheDir, workDir string) (string, bool, error) {
	hash, err := hashBeatVideoInput(in, frames, theme, vp)
	if err != nil {
		return "", false, err
	}
	cachedPath := filepath.Join(cacheDir, hash+".mp4")
	if info, err := os.Stat(cachedPath); err == nil && info.Size() > 0 {
		return cachedPath, true, nil
	}

	durSec := float64(frames) / float64(RenderFPS)
	// Give concat/loop inputs a tiny pad above target duration so trim=end_frame always receives exact frame count.
	inputDurSec := durSec + 0.1
	var args []string
	args = append(args, "-y", "-loglevel", "error")

	if in.Beat.IsSlide() {
		if in.SlidePath == "" {
			return "", false, fmt.Errorf("missing rendered slide PNG")
		}
		args = append(args, "-loop", "1", "-framerate", "60", "-t", fmt.Sprintf("%.6f", inputDurSec), "-i", in.SlidePath)
	} else {
		if len(in.Capture.Frames) == 0 {
			return "", false, fmt.Errorf("browser beat has 0 captured frames")
		}
		listPath := filepath.Join(workDir, fmt.Sprintf("beat_%03d_frames.txt", in.Index))
		if err := writeFrameConcatList(listPath, in.Capture.Frames, inputDurSec); err != nil {
			return "", false, err
		}
		args = append(args, "-f", "concat", "-safe", "0", "-i", listPath)
	}

	inputIdx := 1
	camOverlayIdx := -1
	if in.CameraOverlayPath != "" {
		args = append(args, "-loop", "1", "-framerate", "60", "-t", fmt.Sprintf("%.6f", inputDurSec), "-i", in.CameraOverlayPath)
		camOverlayIdx = inputIdx
		inputIdx++
	}
	calloutOverlayIdx := -1
	if in.CalloutOverlayPath != "" {
		args = append(args, "-loop", "1", "-framerate", "60", "-t", fmt.Sprintf("%.6f", inputDurSec), "-i", in.CalloutOverlayPath)
		calloutOverlayIdx = inputIdx
	}

	filterGraph := buildBeatFilterGraph(in, frames, durSec, vp, camOverlayIdx, calloutOverlayIdx)

	tmpOut := filepath.Join(cacheDir, fmt.Sprintf(".%s-%d.tmp.mp4", hash[:12], os.Getpid()))
	defer os.Remove(tmpOut)

	args = append(args,
		"-filter_complex", filterGraph,
		"-map", "[vout]",
		"-an",
		"-c:v", "libx264", "-preset", "medium", "-crf", "14", "-pix_fmt", "yuv420p",
		"-video_track_timescale", "15360",
		"-color_range", "tv", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
		"-movflags", "+write_colr",
		tmpOut,
	)

	if _, err := ff.Run(ctx, args...); err != nil {
		return "", false, err
	}
	if err := os.Rename(tmpOut, cachedPath); err != nil {
		return "", false, fmt.Errorf("install cached beat video: %w", err)
	}
	return cachedPath, false, nil
}

func buildBeatFilterGraph(in BeatInput, frames int64, durSec float64, vp scene.Viewport, camOverlayIdx, calloutOverlayIdx int) string {
	var filters []string
	// A frame can be larger than the video, which has even sides: Chrome can make the window
	// wider, and a card rounds up. The crop keeps the top-left, where the page is.
	w, h := vp.VideoSize()
	curLabel := "v0"
	if in.Beat.IsSlide() {
		filters = append(filters, fmt.Sprintf("[0:v]fps=60,crop=%d:%d:0:0,scale=%d:%d:flags=lanczos:out_color_matrix=bt709:out_range=limited,setsar=1:1[%s]",
			w, h, w, h, curLabel))
	} else {
		filters = append(filters, fmt.Sprintf("[0:v]fps=60,crop=%d:%d:0:0,scale=%d:%d:flags=lanczos:in_range=full:out_range=limited:in_color_matrix=bt601:out_color_matrix=bt709,setsar=1:1[%s]",
			w, h, w, h, curLabel))
	}

	overlayStartSec := 0.0
	if len(in.Beat.Do) > 0 && in.Capture.ActionsDoneAt > 0 {
		overlayStartSec = min(in.Capture.ActionsDoneAt.Seconds(), max(0.0, durSec-0.2))
	}

	if camOverlayIdx >= 0 {
		filters = append(filters, overlayFilter(curLabel, camOverlayIdx, "vcam", overlayStartSec))
		curLabel = "vcam"
	}

	if in.Beat.Camera != nil && in.Beat.Camera.Zoom != nil && in.Capture.ZoomRect != nil {
		filters = append(filters, zoomFilter(curLabel, "vzoom", frames, overlayStartSec, in.Beat.Camera.Zoom.Scale, *in.Capture.ZoomRect, vp))
		curLabel = "vzoom"
	}

	if calloutOverlayIdx >= 0 {
		filters = append(filters, overlayFilter(curLabel, calloutOverlayIdx, "vcall", overlayStartSec))
		curLabel = "vcall"
	}

	filters = append(filters, fmt.Sprintf("[%s]trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1:1,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv,format=yuv420p[vout]",
		curLabel, frames))
	return strings.Join(filters, ";")
}

func overlayFilter(baseLabel string, inputIdx int, outLabel string, startSec float64) string {
	if startSec > 0 {
		return fmt.Sprintf("[%s][%d:v]overlay=0:0:shortest=1:enable='gte(t,%.3f)'[%s]", baseLabel, inputIdx, startSec, outLabel)
	}
	return fmt.Sprintf("[%s][%d:v]overlay=0:0:shortest=1[%s]", baseLabel, inputIdx, outLabel)
}

// zoomFilter zooms to target, a rectangle in CSS pixels of the viewport vp.
func zoomFilter(inLabel, outLabel string, frames int64, overlayStartSec, scale float64, target browser.Rect, vp scene.Viewport) string {
	if scale <= 1.0 {
		scale = 1.6
	}
	totalFrames := max(int(frames), 2)
	startFrame := 0
	if overlayStartSec > 0 {
		startFrame = min(int(math.Round(overlayStartSec*float64(RenderFPS))), max(0, totalFrames-2))
	}
	activeFrames := max(totalFrames-startFrame, 2)
	ramp := min(24, max(1, activeFrames/3))
	cx, cy := target.Center()
	cx, cy = cx*vp.DeviceScaleFactor, cy*vp.DeviceScaleFactor
	w, h := vp.VideoSize()

	// Smooth cosine ease-in, hold, cosine ease-out zoom centered on target rect.
	pExpr := fmt.Sprintf("if(lt(in,%d),0,if(lt(in,%d),0.5-0.5*cos(PI*(in-%d)/%d),if(gt(in,%d),0.5-0.5*cos(PI*(%d-in)/%d),1)))",
		startFrame, startFrame+ramp, startFrame, ramp, totalFrames-ramp, totalFrames, ramp)
	zExpr := fmt.Sprintf("1+(%.4f-1)*(%s)", scale, pExpr)
	xExpr := fmt.Sprintf("clip(%.2f-(iw/zoom/2),0,iw-iw/zoom)", cx)
	yExpr := fmt.Sprintf("clip(%.2f-(ih/zoom/2),0,ih-ih/zoom)", cy)

	return fmt.Sprintf("[%s]zoompan=z='%s':x='%s':y='%s':d=1:s=%dx%d:fps=60[%s]",
		inLabel, zExpr, xExpr, yExpr, w, h, outLabel)
}

func renderBeatAudio(ctx context.Context, in BeatInput, frames int64, workDir string) (string, error) {
	// 48000 Hz / 60 fps = exactly 800 audio samples per video frame.
	samples := frames * (48000 / RenderFPS)
	durSec := float64(frames) / float64(RenderFPS)
	outPath := filepath.Join(workDir, fmt.Sprintf("beat_%03d_audio.wav", in.Index))

	if in.AudioPath == "" {
		_, err := ff.Run(ctx,
			"-y", "-loglevel", "error",
			"-f", "lavfi", "-i", fmt.Sprintf("anullsrc=r=48000:cl=stereo:d=%.6f", durSec+0.05),
			"-af", fmt.Sprintf("atrim=end_sample=%d,asetpts=PTS-STARTPTS", samples),
			"-c:a", "pcm_s16le", "-ar", "48000", "-ac", "2",
			outPath,
		)
		return outPath, err
	}

	_, err := ff.Run(ctx,
		"-y", "-loglevel", "error",
		"-i", in.AudioPath,
		"-af", fmt.Sprintf("aresample=48000,aformat=sample_fmts=s16:channel_layouts=stereo,apad=whole_len=%d,atrim=end_sample=%d,asetpts=PTS-STARTPTS", samples, samples),
		"-c:a", "pcm_s16le", "-ar", "48000", "-ac", "2",
		outPath,
	)
	return outPath, err
}

func buildLoudnormFilter(ctx context.Context, rawAudioPath string) (string, error) {
	stats, err := ff.MeasureLoudnorm(ctx, rawAudioPath)
	if err != nil {
		return "", fmt.Errorf("loudnorm pass 1: %w", err)
	}
	if strings.EqualFold(stats.InputI, "-inf") {
		// Completely silent track; pass through unchanged.
		return "anull", nil
	}
	return fmt.Sprintf(
		"loudnorm=I=-16:TP=-1.5:LRA=11:measured_I=%s:measured_TP=%s:measured_LRA=%s:measured_thresh=%s:offset=%s:linear=true,aresample=48000",
		stats.InputI, stats.InputTP, stats.InputLRA, stats.InputThresh, stats.TargetOffset,
	), nil
}

func writeFrameConcatList(path string, frames []browser.Frame, totalDurSec float64) error {
	var b strings.Builder
	for i, f := range frames {
		abs, err := filepath.Abs(f.Path)
		if err != nil {
			return err
		}
		var d float64
		if i+1 < len(frames) {
			d = math.Max(frames[i+1].Timestamp-f.Timestamp, 0.001)
		} else {
			d = math.Max(totalDurSec-f.Timestamp, 0.016)
		}
		fmt.Fprintf(&b, "file '%s'\nduration %.6f\n", escapeConcatPath(abs), d)
	}
	lastAbs, err := filepath.Abs(frames[len(frames)-1].Path)
	if err != nil {
		return err
	}
	fmt.Fprintf(&b, "file '%s'\n", escapeConcatPath(lastAbs))
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func writeConcatList(path string, files []string) error {
	var b strings.Builder
	for _, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "file '%s'\n", escapeConcatPath(abs))
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func escapeConcatPath(p string) string {
	return strings.ReplaceAll(p, "'", "'\\''")
}

func hashBeatVideoInput(in BeatInput, frames int64, theme scene.Theme, vp scene.Viewport) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "viewport:%+v\n", vp)
	fmt.Fprintf(h, "%s|%d|%d|%v|%s|%s|%s\n", renderCacheVersion, frames, in.Capture.ActionsDoneAt.Milliseconds(), in.Beat.IsSlide(), theme.Accent, theme.Background, theme.Text)

	if in.Beat.Camera != nil && in.Beat.Camera.Zoom != nil && in.Capture.ZoomRect != nil {
		fmt.Fprintf(h, "zoom:%.4f|%.2f,%.2f,%.2f,%.2f\n",
			in.Beat.Camera.Zoom.Scale,
			in.Capture.ZoomRect.X, in.Capture.ZoomRect.Y, in.Capture.ZoomRect.W, in.Capture.ZoomRect.H)
	}

	hashFile := func(label, p string) error {
		if p == "" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return fmt.Errorf("hash %s (%s): %w", label, p, err)
		}
		defer f.Close()
		fmt.Fprintf(h, "file:%s:", label)
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		h.Write([]byte{'\n'})
		return nil
	}

	if err := hashFile("slide", in.SlidePath); err != nil {
		return "", err
	}
	if err := hashFile("camOverlay", in.CameraOverlayPath); err != nil {
		return "", err
	}
	if err := hashFile("calloutOverlay", in.CalloutOverlayPath); err != nil {
		return "", err
	}
	for i, fr := range in.Capture.Frames {
		fmt.Fprintf(h, "frame:%d:%.4f:", i, fr.Timestamp)
		if err := hashFile("frame", fr.Path); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
