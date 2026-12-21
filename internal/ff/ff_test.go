package ff

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPathAndVersion(t *testing.T) {
	p1, err := Path()
	if err != nil {
		t.Fatalf("Path() failed: %v", err)
	}
	p2, err := Path()
	if err != nil {
		t.Fatalf("second Path() failed: %v", err)
	}
	if p1 != p2 {
		t.Fatalf("Path() not stable: %q vs %q", p1, p2)
	}

	res, err := Run(context.Background(), "-version")
	if err != nil {
		t.Fatalf("Run(-version) failed: %v", err)
	}
	if !strings.Contains(res.Stdout, "ffmpeg version 8.0") {
		t.Fatalf("unexpected ffmpeg version output: %q", res.Stdout)
	}
}

func TestMuxWithChaptersAndProbe(t *testing.T) {
	dir := t.TempDir()
	metaPath := filepath.Join(dir, "chapters.txt")
	meta := `;FFMETADATA1
[CHAPTER]
TIMEBASE=1/1000
START=0
END=500
title=Before

[CHAPTER]
TIMEBASE=1/1000
START=500
END=1000
title=Save view
`
	if err := os.WriteFile(metaPath, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}

	outPath := filepath.Join(dir, "out.mp4")
	_, err := Run(context.Background(),
		"-y",
		"-f", "lavfi", "-i", "color=c=0x112233:s=1920x1080:r=60:d=1",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo:d=1",
		"-f", "ffmetadata", "-i", metaPath,
		"-map", "0:v", "-map", "1:a", "-map_metadata", "2", "-map_chapters", "2",
		"-vf", "setsar=1:1,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv,format=yuv420p",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "28",
		"-color_range", "tv", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
		"-c:a", "aac", "-b:a", "128k", "-shortest",
		"-movflags", "+faststart+write_colr",
		outPath,
	)
	if err != nil {
		t.Fatalf("mux failed: %v", err)
	}

	info, err := Probe(outPath)
	if err != nil {
		t.Fatalf("Probe failed: %v", err)
	}
	if info.Video == nil {
		t.Fatal("missing video track")
	}
	if info.Video.Codec != "avc1" || info.Video.Width != 1920 || info.Video.Height != 1080 {
		t.Fatalf("unexpected video track: %+v", info.Video)
	}
	if info.Video.Frames != 60 || info.Video.FPS < 59 {
		t.Fatalf("unexpected frames/fps: frames=%d fps=%.2f", info.Video.Frames, info.Video.FPS)
	}
	if !info.Video.IsSquarePixels() {
		t.Fatalf("expected SAR 1:1, got %d:%d", info.Video.SARNum, info.Video.SARDen)
	}
	if !info.Video.IsBT709() {
		t.Fatalf("expected bt709, got %+v", info.Video)
	}
	if info.Audio == nil || info.Audio.Codec != "mp4a" {
		t.Fatalf("expected mp4a audio track, got %+v", info.Audio)
	}
	if len(info.Chapters) != 2 {
		t.Fatalf("expected 2 chapters, got %d: %+v", len(info.Chapters), info.Chapters)
	}
	if info.Chapters[0].Title != "Before" || info.Chapters[0].Start != 0 {
		t.Fatalf("unexpected chapter 0: %+v", info.Chapters[0])
	}
	if info.Chapters[1].Title != "Save view" || info.Chapters[1].Start != 500*time.Millisecond {
		t.Fatalf("unexpected chapter 1: %+v", info.Chapters[1])
	}
}

func TestParseLoudnormJSON(t *testing.T) {
	valid := `noise {"input_i":"-18.50","input_tp":"-2.10","input_lra":"5.40","input_thresh":"-29.00","target_offset":"0.40"}`
	stats, err := ParseLoudnormJSON(valid)
	if err != nil || stats.InputI != "-18.50" {
		t.Fatalf("ParseLoudnormJSON valid failed: %+v, %v", stats, err)
	}

	silence := `{"input_i":"-inf","input_tp":"-inf","input_lra":"0.00","input_thresh":"-inf","target_offset":"inf"}`
	if stats, err := ParseLoudnormJSON(silence); err != nil || stats.InputI != "-inf" {
		t.Fatalf("ParseLoudnormJSON silence failed: %+v, %v", stats, err)
	}

	for _, bad := range []string{
		`{}`,
		`{"input_i":""}`,
		`{"input_i":"-16.0","input_tp":"-2.0"}`,
		`no json here`,
	} {
		if _, err := ParseLoudnormJSON(bad); err == nil {
			t.Fatalf("expected error for malformed loudnorm JSON %q", bad)
		}
	}
}

func TestBS1770MatchesFFmpegLoudnorm(t *testing.T) {
	const rate = 48000
	const totalFrames = rate * 10
	pcm := make([]byte, totalFrames*4)
	for i := range totalFrames {
		env := 0.25
		if i < rate*2 || i >= rate*8 {
			env = 0.0
		}
		v := env * math.Sin(2*math.Pi*440*float64(i)/rate)
		s := uint16(int16(math.Round(v * 32767)))
		binary.LittleEndian.PutUint16(pcm[i*4:], s)
		binary.LittleEndian.PutUint16(pcm[i*4+2:], s)
	}

	got := MeasureLoudnessPCM48kStereo(pcm)
	if !got.Finite {
		t.Fatal("expected finite loudness")
	}

	dir := t.TempDir()
	wavPath := filepath.Join(dir, "in.wav")
	wav := make([]byte, 44+len(pcm))
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(36+len(pcm)))
	copy(wav[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 2)
	binary.LittleEndian.PutUint32(wav[24:28], rate)
	binary.LittleEndian.PutUint32(wav[28:32], rate*4)
	binary.LittleEndian.PutUint16(wav[32:34], 4)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(len(pcm)))
	copy(wav[44:], pcm)
	if err := os.WriteFile(wavPath, wav, 0o600); err != nil {
		t.Fatal(err)
	}
	ffStats, err := MeasureLoudnorm(context.Background(), wavPath)
	if err != nil {
		t.Fatal(err)
	}
	ffI, err := strconv.ParseFloat(ffStats.InputI, 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("BS.1770 got: I=%.2f TP=%.2f LRA=%.2f | ffmpeg: I=%s TP=%s LRA=%s",
		got.IntegratedLUFS, got.TruePeakDBTP, got.LRA, ffStats.InputI, ffStats.InputTP, ffStats.InputLRA)
	if math.Abs(got.IntegratedLUFS-ffI) > 0.25 {
		t.Fatalf("BS.1770 I=%.2f LUFS vs ffmpeg loudnorm=%.2f LUFS", got.IntegratedLUFS, ffI)
	}

	NormalizePCM48kStereo(pcm, -16.0, -1.5)
	after := MeasureLoudnessPCM48kStereo(pcm)
	if math.Abs(after.IntegratedLUFS-(-16.0)) > 0.1 {
		t.Fatalf("normalized I=%.2f LUFS, want -16.0", after.IntegratedLUFS)
	}

	normPath := filepath.Join(dir, "norm.wav")
	copy(wav[44:], pcm)
	if err := os.WriteFile(normPath, wav, 0o600); err != nil {
		t.Fatal(err)
	}
	normStats, err := MeasureLoudnorm(context.Background(), normPath)
	if err != nil {
		t.Fatal(err)
	}
	normI, err := strconv.ParseFloat(normStats.InputI, 64)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(normI-(-16.0)) > 0.25 {
		t.Fatalf("ffmpeg loudnorm on normalized WAV = %.2f LUFS, want -16.0 +/- 0.25", normI)
	}
}
