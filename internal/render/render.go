package render

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/scene"
	"github.com/r13v/reel/internal/tts"
)

const (
	renderCacheVersion = "reel-render-v8"
)

type Options struct {
	OutDir   string
	CacheDir string
	Title    string
	Theme    scene.Theme
	Viewport scene.Viewport
	Video    scene.Video
}

type Result struct {
	Timeline       Timeline
	VideoPath      string
	SRTPath        string
	VTTPath        string
	TranscriptPath string
	CachedBeats    int
}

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

	rv := opts.Video.Resolve()
	tl, err := BuildTimelineForFPS(inputs, rv.FPS)
	if err != nil {
		return nil, err
	}

	workDir, err := os.MkdirTemp("", "reel-render-*")
	if err != nil {
		return nil, fmt.Errorf("create render work dir: %w", err)
	}
	defer os.RemoveAll(workDir)

	resolvedTheme := scene.DefaultTheme().Merge(opts.Theme.Trimmed())
	vp := opts.Viewport.OrDesktop()
	videoSegs, cachedBeats, err := renderBeats(ctx, inputs, tl, resolvedTheme, vp, rv, cacheDir, workDir)
	if err != nil {
		return nil, err
	}

	vidListPath := filepath.Join(workDir, "video_concat.txt")
	if err := writeConcatList(vidListPath, videoSegs); err != nil {
		return nil, err
	}

	rawAudioPath := filepath.Join(workDir, "audio_raw.wav")
	if err := buildRawAudioWAV(inputs, tl, rawAudioPath); err != nil {
		return nil, fmt.Errorf("assemble beat audio: %w", err)
	}

	videoPath := filepath.Join(opts.OutDir, "video.mp4")
	if err := muxFinalVideo(ctx, vidListPath, rawAudioPath, tl, workDir, videoPath); err != nil {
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

func renderBeats(ctx context.Context, inputs []BeatInput, tl Timeline, theme scene.Theme, vp scene.Viewport, rv scene.ResolvedVideo, cacheDir, workDir string) ([]string, int, error) {
	videoSegs := make([]string, len(inputs))
	cachedBeats := 0
	for i, in := range inputs {
		bt := tl.Beats[i]
		segPath, cached, err := renderBeatVideo(ctx, in, bt.Frames, theme, vp, rv, cacheDir, workDir)
		if err != nil {
			return nil, 0, fmt.Errorf("render video beat[%d]: %w", i, err)
		}
		videoSegs[i] = segPath
		if cached {
			cachedBeats++
		}
	}
	return videoSegs, cachedBeats, nil
}

func muxFinalVideo(ctx context.Context, vidListPath, rawAudioPath string, tl Timeline, workDir, videoPath string) error {
	muxArgs := []string{
		"-y", "-loglevel", "error",
		"-threads", "1", "-filter_threads", "1", "-filter_complex_threads", "1",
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
		"-c:a", "aac", "-aac_coder", "fast", "-b:a", "192k", "-ar", "48000", "-ac", "2",
		"-movflags", "+faststart+write_colr",
		videoPath,
	)

	if _, err := ff.Run(ctx, muxArgs...); err != nil {
		return fmt.Errorf("final MP4 mux: %w", err)
	}
	return nil
}

func renderBeatVideo(ctx context.Context, in BeatInput, frames int64, theme scene.Theme, vp scene.Viewport, rv scene.ResolvedVideo, cacheDir, workDir string) (string, bool, error) {
	hash, err := hashBeatVideoInput(in, frames, theme, vp, rv)
	if err != nil {
		return "", false, err
	}
	cachedPath := filepath.Join(cacheDir, hash+".mp4")
	if info, err := os.Stat(cachedPath); err == nil && info.Size() > 0 {
		return cachedPath, true, nil
	}

	tmpOut := filepath.Join(cacheDir, fmt.Sprintf(".%s-%d.tmp.mp4", hash[:12], os.Getpid()))
	defer os.Remove(tmpOut)

	if in.Beat.IsSlide() {
		if in.SlidePath == "" {
			return "", false, fmt.Errorf("missing rendered slide PNG")
		}
		if err := renderSlideBeat(ctx, in, frames, vp, rv, workDir, tmpOut); err != nil {
			return "", false, err
		}
	} else {
		if len(in.Capture.Frames) == 0 {
			return "", false, fmt.Errorf("browser beat has 0 captured frames")
		}
		if err := renderBrowserBeat(ctx, in, frames, vp, rv, workDir, tmpOut); err != nil {
			return "", false, err
		}
	}

	if err := os.Rename(tmpOut, cachedPath); err != nil {
		return "", false, fmt.Errorf("install cached beat video: %w", err)
	}
	return cachedPath, false, nil
}

func videoTrackTimescale(fps int) int {
	if fps == 60 {
		return 15360
	}
	return fps * 1000
}

func x264EncodeArgs(rv scene.ResolvedVideo) []string {
	keyint := rv.FPS * 10
	var params string
	if rv.X264Preset == "ultrafast" {
		params = fmt.Sprintf("threads=1:lookahead-threads=1:sync-lookahead=0:bframes=%d:b-adapt=0:b-pyramid=none:me=dia:merange=4:no-chroma-me=1:deadzone-inter=32:deadzone-intra=32:keyint=%d", rv.BFrames, keyint)
	} else {
		params = fmt.Sprintf("threads=1:bframes=%d:b-adapt=0:b-pyramid=none:keyint=%d", rv.BFrames, keyint)
	}
	rateFlag := "-crf"
	if rv.UseQP {
		rateFlag = "-qp"
	}
	return []string{
		"-c:v", "libx264", "-threads", "1", "-preset", rv.X264Preset, rateFlag, fmt.Sprintf("%d", rv.CRF), "-x264-params", params, "-pix_fmt", "yuv420p",
		"-video_track_timescale", fmt.Sprintf("%d", videoTrackTimescale(rv.FPS)),
		"-color_range", "tv", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
		"-movflags", "+write_colr",
	}
}

func renderSlideBeat(ctx context.Context, in BeatInput, frames int64, vp scene.Viewport, rv scene.ResolvedVideo, workDir, outPath string) error {
	chunk := rv.ChunkFrames
	if chunk <= 0 || frames <= chunk*2 {
		return encodeStaticChunk(ctx, in.SlidePath, true, "", "", frames, vp, rv, workDir, fmt.Sprintf("beat_%03d_slide", in.Index), outPath)
	}
	chunkPath := filepath.Join(workDir, fmt.Sprintf("beat_%03d_slide_chunk.mp4", in.Index))
	if err := encodeStaticChunk(ctx, in.SlidePath, true, "", "", chunk, vp, rv, workDir, fmt.Sprintf("beat_%03d_slide", in.Index), chunkPath); err != nil {
		return err
	}
	reps := int(frames / chunk)
	rem := frames % chunk
	parts := make([]string, 0, reps+1)
	for range reps {
		parts = append(parts, chunkPath)
	}
	if rem > 0 {
		remPath := filepath.Join(workDir, fmt.Sprintf("beat_%03d_slide_rem.mp4", in.Index))
		if err := encodeStaticChunk(ctx, in.SlidePath, true, "", "", rem, vp, rv, workDir, fmt.Sprintf("beat_%03d_slide_rem", in.Index), remPath); err != nil {
			return err
		}
		parts = append(parts, remPath)
	}
	return concatCopyFrames(ctx, parts, frames, rv.FPS, workDir, fmt.Sprintf("beat_%03d_slide_concat.txt", in.Index), outPath)
}

func renderBrowserBeat(ctx context.Context, in BeatInput, frames int64, vp scene.Viewport, rv scene.ResolvedVideo, workDir, outPath string) error {
	durSec := float64(frames) / float64(rv.FPS)
	overlayStartSec := beatOverlayStartSec(in, durSec)
	hasZoom := in.Beat.Camera != nil && in.Beat.Camera.Zoom != nil && in.Capture.ZoomRect != nil

	if !hasZoom && rv.ChunkFrames > 0 {
		lastChange := in.Capture.Frames[len(in.Capture.Frames)-1].Timestamp
		if in.CameraOverlayPath != "" || in.CalloutOverlayPath != "" {
			lastChange = max(lastChange, overlayStartSec)
		}
		minActive := max(int64(math.Ceil(lastChange*float64(rv.FPS)))+2, 1)
		chunk := rv.ChunkFrames
		tailChunks := (frames - minActive) / chunk
		if tailChunks >= 3 {
			activeFrames := frames - tailChunks*chunk
			activePath := filepath.Join(workDir, fmt.Sprintf("beat_%03d_active.mp4", in.Index))
			if err := encodeBrowserSegment(ctx, in, activeFrames, overlayStartSec, vp, rv, workDir, activePath); err != nil {
				return err
			}
			lastFrame := in.Capture.Frames[len(in.Capture.Frames)-1].Path
			tailChunk := filepath.Join(workDir, fmt.Sprintf("beat_%03d_tail_chunk.mp4", in.Index))
			if err := encodeStaticChunk(ctx, lastFrame, false, in.CameraOverlayPath, in.CalloutOverlayPath, chunk, vp, rv, workDir, fmt.Sprintf("beat_%03d_tail", in.Index), tailChunk); err != nil {
				return err
			}
			parts := make([]string, 0, 1+int(tailChunks))
			parts = append(parts, activePath)
			for range int(tailChunks) {
				parts = append(parts, tailChunk)
			}
			return concatCopyFrames(ctx, parts, frames, rv.FPS, workDir, fmt.Sprintf("beat_%03d_tail_concat.txt", in.Index), outPath)
		}
	}

	return encodeBrowserSegment(ctx, in, frames, overlayStartSec, vp, rv, workDir, outPath)
}

func baseScaleFilter(isSlide, downscaled bool, w, h int, outLabel string) string {
	switch {
	case isSlide:
		return fmt.Sprintf("[0:v]crop=%d:%d:0:0,scale=%d:%d:flags=bilinear:out_color_matrix=bt709:out_range=limited,setsar=1:1,format=yuv420p[%s]",
			w, h, w, h, outLabel)
	case downscaled:
		return fmt.Sprintf("[0:v]scale=%d:%d:flags=bilinear:in_range=full:out_range=limited:in_color_matrix=bt601:out_color_matrix=bt709,setsar=1:1,format=yuv420p[%s]",
			w, h, outLabel)
	default:
		return fmt.Sprintf("[0:v]crop=%d:%d:0:0,scale=%d:%d:flags=fast_bilinear:in_range=full:out_range=limited:in_color_matrix=bt601:out_color_matrix=bt709,setsar=1:1,format=yuv420p[%s]",
			w, h, w, h, outLabel)
	}
}

func encodeStaticChunk(ctx context.Context, imgPath string, isSlide bool, camOverlay, calloutOverlay string, frames int64, vp scene.Viewport, rv scene.ResolvedVideo, workDir, tag, outPath string) error {
	inputDurSec := float64(frames)/float64(rv.FPS) + 0.1
	listPath := filepath.Join(workDir, tag+"_chunk.txt")
	if err := writeSlideConcatList(listPath, imgPath, inputDurSec); err != nil {
		return err
	}

	args := []string{
		"-y", "-loglevel", "error",
		"-threads", "1", "-filter_threads", "1", "-filter_complex_threads", "1",
		"-f", "concat", "-safe", "0", "-i", listPath,
	}
	w, h := rv.OutputSize(vp)
	srcW, srcH := vp.VideoSize()
	var filters []string
	curLabel := "v0"
	filters = append(filters, baseScaleFilter(isSlide, w < srcW || h < srcH, w, h, curLabel))
	inputIdx := 1
	if camOverlay != "" {
		args = append(args, "-i", camOverlay)
		filters = append(filters, overlayFilter(curLabel, inputIdx, "vcam", 0))
		curLabel = "vcam"
		inputIdx++
	}
	if calloutOverlay != "" {
		args = append(args, "-i", calloutOverlay)
		filters = append(filters, overlayFilter(curLabel, inputIdx, "vcall", 0))
		curLabel = "vcall"
	}
	filters = append(filters, fmt.Sprintf("[%s]fps=%d,trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1:1,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv,format=yuv420p[vout]",
		curLabel, rv.FPS, frames))

	args = append(args,
		"-filter_complex", strings.Join(filters, ";"),
		"-map", "[vout]",
		"-an",
	)
	args = append(args, x264EncodeArgs(rv)...)
	args = append(args, outPath)
	_, err := ff.Run(ctx, args...)
	return err
}

func encodeBrowserSegment(ctx context.Context, in BeatInput, frames int64, overlayStartSec float64, vp scene.Viewport, rv scene.ResolvedVideo, workDir, outPath string) error {
	durSec := float64(frames) / float64(rv.FPS)
	inputDurSec := durSec + 0.1
	args := []string{
		"-y", "-loglevel", "error",
		"-threads", "1", "-filter_threads", "1", "-filter_complex_threads", "1",
	}

	splitAt := 0.0
	if in.CameraOverlayPath != "" || in.CalloutOverlayPath != "" {
		splitAt = overlayStartSec
	}
	listPath := filepath.Join(workDir, fmt.Sprintf("beat_%03d_frames.txt", in.Index))
	if err := writeFrameConcatList(listPath, in.Capture.Frames, inputDurSec, splitAt); err != nil {
		return err
	}
	args = append(args, "-f", "concat", "-safe", "0", "-i", listPath)

	inputIdx := 1
	camOverlayIdx := -1
	if in.CameraOverlayPath != "" {
		args = append(args, "-i", in.CameraOverlayPath)
		camOverlayIdx = inputIdx
		inputIdx++
	}
	calloutOverlayIdx := -1
	if in.CalloutOverlayPath != "" {
		args = append(args, "-i", in.CalloutOverlayPath)
		calloutOverlayIdx = inputIdx
	}

	filterGraph := buildBeatFilterGraph(in, frames, overlayStartSec, vp, rv, camOverlayIdx, calloutOverlayIdx)
	args = append(args,
		"-filter_complex", filterGraph,
		"-map", "[vout]",
		"-an",
	)
	args = append(args, x264EncodeArgs(rv)...)
	args = append(args, outPath)
	_, err := ff.Run(ctx, args...)
	return err
}

func concatCopyFrames(ctx context.Context, files []string, frames int64, fps int, workDir, listName, outPath string) error {
	listPath := filepath.Join(workDir, listName)
	if err := writeConcatList(listPath, files); err != nil {
		return err
	}
	_, err := ff.Run(ctx,
		"-y", "-loglevel", "error",
		"-threads", "1",
		"-f", "concat", "-safe", "0", "-i", listPath,
		"-c:v", "copy",
		"-frames:v", fmt.Sprintf("%d", frames),
		"-video_track_timescale", fmt.Sprintf("%d", videoTrackTimescale(fps)),
		"-movflags", "+write_colr",
		outPath,
	)
	return err
}

func beatOverlayStartSec(in BeatInput, durSec float64) float64 {
	if len(in.Beat.Do) > 0 && in.Capture.ActionsDoneAt > 0 {
		return min(in.Capture.ActionsDoneAt.Seconds(), max(0.0, durSec-0.2))
	}
	return 0.0
}

func buildBeatFilterGraph(in BeatInput, frames int64, overlayStartSec float64, vp scene.Viewport, rv scene.ResolvedVideo, camOverlayIdx, calloutOverlayIdx int) string {
	var filters []string
	w, h := rv.OutputSize(vp)
	srcW, srcH := vp.VideoSize()
	fps := rv.FPS
	curLabel := "v0"
	filters = append(filters, baseScaleFilter(in.Beat.IsSlide(), w < srcW || h < srcH, w, h, curLabel))

	if camOverlayIdx >= 0 {
		filters = append(filters, overlayFilter(curLabel, camOverlayIdx, "vcam", overlayStartSec))
		curLabel = "vcam"
	}

	hasZoom := in.Beat.Camera != nil && in.Beat.Camera.Zoom != nil && in.Capture.ZoomRect != nil
	if hasZoom {
		filters = append(filters, fmt.Sprintf("[%s]fps=%d[vfps]", curLabel, fps))
		filters = append(filters, zoomFilter("vfps", "vzoom", frames, overlayStartSec, in.Beat.Camera.Zoom.EffectiveScale(), *in.Capture.ZoomRect, vp, w, h, fps))
		curLabel = "vzoom"
		if calloutOverlayIdx >= 0 {
			filters = append(filters, overlayFilter(curLabel, calloutOverlayIdx, "vcall", overlayStartSec))
			curLabel = "vcall"
		}
		filters = append(filters, fmt.Sprintf("[%s]trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1:1,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv,format=yuv420p[vout]",
			curLabel, frames))
		return strings.Join(filters, ";")
	}

	if calloutOverlayIdx >= 0 {
		filters = append(filters, overlayFilter(curLabel, calloutOverlayIdx, "vcall", overlayStartSec))
		curLabel = "vcall"
	}

	filters = append(filters, fmt.Sprintf("[%s]fps=%d,trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1:1,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv,format=yuv420p[vout]",
		curLabel, fps, frames))
	return strings.Join(filters, ";")
}

func overlayFilter(baseLabel string, inputIdx int, outLabel string, startSec float64) string {
	if startSec > 0 {
		return fmt.Sprintf("[%s][%d:v]overlay=0:0:eof_action=repeat:enable='gte(t,%.4f)'[%s]", baseLabel, inputIdx, max(0.0, startSec-0.0005), outLabel)
	}
	return fmt.Sprintf("[%s][%d:v]overlay=0:0:eof_action=repeat[%s]", baseLabel, inputIdx, outLabel)
}

func zoomFilter(inLabel, outLabel string, frames int64, overlayStartSec, scale float64, target media.Rect, vp scene.Viewport, w, h, fps int) string {
	totalFrames := max(int(frames), 2)
	startFrame := 0
	if overlayStartSec > 0 {
		startFrame = min(int(math.Round(overlayStartSec*float64(fps))), max(0, totalFrames-2))
	}
	activeFrames := max(totalFrames-startFrame, 2)
	ramp := min(max(1, int(math.Round(0.4*float64(fps)))), max(1, activeFrames/3))
	cx, cy := target.Center()
	cx = cx * float64(w) / float64(vp.Width)
	cy = cy * float64(h) / float64(vp.Height)

	pExpr := fmt.Sprintf("if(lt(in,%d),0,if(lt(in,%d),0.5-0.5*cos(PI*(in-%d)/%d),if(gt(in,%d),0.5-0.5*cos(PI*(%d-in)/%d),1)))",
		startFrame, startFrame+ramp, startFrame, ramp, totalFrames-ramp, totalFrames, ramp)
	zExpr := fmt.Sprintf("1+(%.4f-1)*(%s)", scale, pExpr)
	xExpr := fmt.Sprintf("clip(%.2f-(iw/zoom/2),0,iw-iw/zoom)", cx)
	yExpr := fmt.Sprintf("clip(%.2f-(ih/zoom/2),0,ih-ih/zoom)", cy)

	return fmt.Sprintf("[%s]zoompan=z='%s':x='%s':y='%s':d=1:s=%dx%d:fps=%d[%s]",
		inLabel, zExpr, xExpr, yExpr, w, h, fps, outLabel)
}

func buildRawAudioWAV(inputs []BeatInput, tl Timeline, outPath string) error {
	const outRate = 48000
	fps := tl.FPS
	if fps <= 0 {
		fps = RenderFPS
	}
	totalSamples := int64(math.Round(float64(tl.TotalFrames) * float64(outRate) / float64(fps)))
	pcmData := make([]byte, totalSamples*4)

	var frameCursor int64
	var sampleOffset int64
	for i, in := range inputs {
		frameCursor += tl.Beats[i].Frames
		nextOffset := int64(math.Round(float64(frameCursor) * float64(outRate) / float64(fps)))
		beatSamples := nextOffset - sampleOffset
		if in.AudioPath != "" && beatSamples > 0 {
			if err := writeBeatPCM(in.AudioPath, pcmData[sampleOffset*4:(sampleOffset+beatSamples)*4], outRate); err != nil {
				return fmt.Errorf("beat[%d] audio: %w", i, err)
			}
		}
		sampleOffset = nextOffset
	}

	ff.NormalizePCM48kStereo(pcmData, -16.0, -1.5)

	wavBytes, err := tts.EncodeWAV(tts.PCM{SampleRate: outRate, Channels: 2, Data: pcmData})
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, wavBytes, 0o600)
}

func writeBeatPCM(audioPath string, dst []byte, outRate int) error {
	raw, err := os.ReadFile(audioPath)
	if err != nil {
		return err
	}
	pcm, err := tts.DecodeWAV(raw)
	if err != nil {
		return err
	}
	srcFrames := len(pcm.Data) / (pcm.Channels * 2)
	if srcFrames == 0 {
		return nil
	}
	dstFrames := len(dst) / 4
	ratio := float64(pcm.SampleRate) / float64(outRate)
	outCount := min(dstFrames, int(math.Floor(float64(srcFrames)/ratio)))

	readSample := func(frame, ch int) float64 {
		idx := (frame*pcm.Channels + ch) * 2
		return float64(int16(binary.LittleEndian.Uint16(pcm.Data[idx : idx+2]))) //nolint:gosec // G115: PCM s16le two's complement bit reinterpretation
	}
	clampI16 := func(v float64) uint16 {
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		return uint16(int16(math.Round(v))) //nolint:gosec // G115: clamped to int16 range and stored as little-endian PCM s16le bits
	}

	for j := range outCount {
		pos := float64(j) * ratio
		i0 := int(pos)
		frac := pos - float64(i0)
		i1 := min(i0+1, srcFrames-1)
		l := readSample(i0, 0)*(1-frac) + readSample(i1, 0)*frac
		r := l
		if pcm.Channels > 1 {
			r = readSample(i0, 1)*(1-frac) + readSample(i1, 1)*frac
		}
		binary.LittleEndian.PutUint16(dst[j*4:], clampI16(l))
		binary.LittleEndian.PutUint16(dst[j*4+2:], clampI16(r))
	}
	return nil
}

func writeSlideConcatList(path, slidePath string, totalDurSec float64) error {
	abs, err := filepath.Abs(slidePath)
	if err != nil {
		return err
	}
	esc := escapeConcatPath(abs)
	content := fmt.Sprintf("file '%s'\nduration %.6f\nfile '%s'\n", esc, math.Max(totalDurSec, 0.016), esc)
	return os.WriteFile(path, []byte(content), 0o600)
}

func writeFrameConcatList(path string, frames []media.Frame, totalDurSec, splitAt float64) error {
	var b strings.Builder
	curT := 0.0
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
		esc := escapeConcatPath(abs)
		if splitAt > 0 && curT+0.001 < splitAt && splitAt+0.001 < curT+d {
			d1 := splitAt - curT
			d2 := d - d1
			fmt.Fprintf(&b, "file '%s'\nduration %.6f\nfile '%s'\nduration %.6f\n", esc, d1, esc, d2)
		} else {
			fmt.Fprintf(&b, "file '%s'\nduration %.6f\n", esc, d)
		}
		curT += d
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

func hashBeatVideoInput(in BeatInput, frames int64, theme scene.Theme, vp scene.Viewport, rv scene.ResolvedVideo) (string, error) {
	h := sha256.New()
	outW, outH := rv.OutputSize(vp)
	fmt.Fprintf(h, "viewport:%+v\n", vp)
	fmt.Fprintf(h, "video:%s|%dx%d|%d|%s|%d|%v|%d\n", rv.Preset, outW, outH, rv.FPS, rv.X264Preset, rv.CRF, rv.UseQP, rv.BFrames)
	fmt.Fprintf(h, "%s|%d|%d|%v|%s|%s|%s\n", renderCacheVersion, frames, in.Capture.ActionsDoneAt.Milliseconds(), in.Beat.IsSlide(), theme.Accent, theme.Background, theme.Text)

	if in.Beat.Camera != nil && in.Beat.Camera.Zoom != nil && in.Capture.ZoomRect != nil {
		fmt.Fprintf(h, "zoom:%.4f|%.2f,%.2f,%.2f,%.2f\n",
			in.Beat.Camera.Zoom.EffectiveScale(),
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
