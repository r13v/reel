package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/record"
	"github.com/r13v/reel/internal/scene"
	"github.com/r13v/reel/skill"
)

var version = "dev"

const helpText = `reel — record narrated 60fps web app walkthrough videos from a YAML scene

Usage:
  reel                                    Show this help
  reel --version                          Print version
  reel status                             Check Chrome, embedded ffmpeg, profile, config, and TTS
  reel config set <provider>              Configure TTS credentials/defaults in ~/.reel/config.yaml
  reel config unset <provider>            Remove provider from ~/.reel/config.yaml
  reel config theme [flags]               Customize default accent/background/text colors
  reel config path                        Print config file path
  reel update                             Update reel to the latest release
  reel skill [references/<name>.md]      Print the agent guide (SKILL.md), or a reference it points to
  reel preview [--attach] [--out <dir>] <scene.yaml>
                                          Run scene visibly in Chrome (no TTS, no recording)
  reel record [--attach] [--out <dir>] [--preset fast|balanced|archival] [--video-size WxH] [--fps N] [--crf N] [--viewport WxH] [--no-review] <scene.yaml>
                                          Narrate, capture, render MP4 + subtitles + out/review/
  reel browser [url]                      Open ~/.reel/chrome visibly for manual login/setup

For LLM agents: run 'reel status' to check setup and 'reel skill' to read the complete YAML schema, locators, pacing, and camera guide.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "reel: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		_, err := fmt.Fprint(stdout, helpText)
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "--version", "version":
		if len(args) != 1 {
			return fmt.Errorf("usage: reel --version")
		}
		_, err := fmt.Fprintln(stdout, version)
		return err
	case "status":
		return runStatus(ctx, args[1:], stdout)
	case "config":
		return runConfig(args[1:], defaultConfigIO(stdout))
	case "update":
		if len(args) != 1 {
			return fmt.Errorf("usage: reel update")
		}
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate current executable: %w", err)
		}
		return runUpdate(ctx, exe, os.Getenv("REEL_RELEASE_BASE_URL"), execCmd, os.Stdin, stdout, os.Stderr)
	case "skill":
		switch len(args) {
		case 1:
			_, err := fmt.Fprint(stdout, skill.Markdown)
			return err
		case 2:
			ref, err := skill.Reference(args[1])
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(stdout, ref)
			return err
		default:
			return fmt.Errorf("usage: reel skill [references/<name>.md]")
		}
	case "preview":
		return runPreview(ctx, args[1:])
	case "record":
		return runRecord(ctx, args[1:])
	case "browser":
		return runBrowser(ctx, args[1:])
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], helpText)
	}
}

func runBrowser(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("browser", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: reel browser [url]")
	}
	var startURL string
	if fs.NArg() == 1 {
		startURL = fs.Arg(0)
	}
	profileDir, err := browser.DefaultProfileDir()
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Opening Chrome with profile %s (close the window when done)...\n", profileDir)
	return browser.OpenInteractive(ctx, profileDir, startURL)
}

func parseSceneFlags(name, outHelp string, args []string) (string, record.Options, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	attach := fs.Bool("attach", false, "attach to running Chrome via chrome://inspect/#remote-debugging")
	outDir := fs.String("out", "out", outHelp)
	if err := fs.Parse(args); err != nil {
		return "", record.Options{}, err
	}
	if fs.NArg() != 1 {
		return "", record.Options{}, fmt.Errorf("usage: reel %s [--attach] [--out <dir>] <scene.yaml>", name)
	}
	return fs.Arg(0), record.Options{Attach: *attach, OutDir: *outDir, Log: os.Stderr}, nil
}

func runPreview(ctx context.Context, args []string) error {
	path, opts, err := parseSceneFlags("preview", "output directory for fail/, the report of a failed step", args)
	if err != nil {
		return err
	}
	return record.Preview(ctx, path, opts)
}

func parseSizeFlag(flagName, raw string) (*scene.Size, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(raw)), "x")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid --%s %q (expected WxH, e.g. 1280x720)", flagName, raw)
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid --%s %q (expected positive WxH, e.g. 1280x720)", flagName, raw)
	}
	return &scene.Size{Width: w, Height: h}, nil
}

func runRecord(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	attach := fs.Bool("attach", false, "attach to running Chrome via chrome://inspect/#remote-debugging")
	outDir := fs.String("out", "out", "output directory for video.mp4, subtitles, transcript, and review/")
	preset := fs.String("preset", "", "video preset: fast, balanced, or archival")
	videoSize := fs.String("video-size", "", "downscale output video to fit WxH while preserving page viewport (e.g. 1280x720)")
	fps := fs.Int("fps", 0, "target output frame rate (1..60)")
	crf := fs.Int("crf", -1, "override x264 CRF (0..51)")
	viewport := fs.String("viewport", "", "override page CSS viewport as WxH (e.g. 1280x720)")
	noReview := fs.Bool("no-review", false, "skip out/review/ generation")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: reel record [--attach] [--out <dir>] [--preset fast|balanced|archival] [--video-size WxH] [--fps N] [--crf N] [--viewport WxH] [--no-review] <scene.yaml>")
	}
	opts := record.Options{
		Attach: *attach,
		OutDir: *outDir,
		Log:    os.Stderr,
		Video: scene.Video{
			Preset: *preset,
			FPS:    *fps,
		},
	}
	if *videoSize != "" {
		sz, err := parseSizeFlag("video-size", *videoSize)
		if err != nil {
			return err
		}
		opts.Video.Size = sz
	}
	if *crf >= 0 {
		v := *crf
		opts.Video.CRF = &v
	}
	if *noReview {
		f := false
		opts.Video.Review = &f
	}
	if *viewport != "" {
		sz, err := parseSizeFlag("viewport", *viewport)
		if err != nil {
			return err
		}
		opts.Viewport = sz
	}
	res, err := record.Record(ctx, fs.Arg(0), opts)
	if err != nil {
		return err
	}
	printRecordSummary(res)
	return nil
}

func printRecordSummary(res *record.Result) {
	r, rep := res.Render, res.Review
	if rep != nil {
		fmt.Printf("video:      %s (%.2fs, %dx%d, SAR %s, %s+%s, bt709=%v, %d chapters)\n",
			r.VideoPath, rep.DurationSec, rep.Width, rep.Height, rep.SAR,
			rep.VideoCodec, rep.AudioCodec, rep.ColorBT709, len(rep.Chapters))
		fmt.Printf("loudness:   I=%s LUFS (target -16.0), TP=%s dBTP, LRA=%s LU\n",
			rep.Loudness.IntegratedLUFS, rep.Loudness.TruePeakDBTP, rep.Loudness.LRA)
		fmt.Printf("freezes>4s: %d\n", len(rep.Freezes))
	} else if probe, err := ff.Probe(r.VideoPath); err == nil && probe.Video != nil {
		audioCodec := "none"
		if probe.Audio != nil {
			audioCodec = probe.Audio.Codec
		}
		fmt.Printf("video:      %s (%.2fs, %dx%d, %.0ffps, SAR %d:%d, %s+%s, bt709=%v, %d chapters)\n",
			r.VideoPath, probe.Duration.Seconds(), probe.Video.Width, probe.Video.Height, probe.Video.FPS,
			probe.Video.SARNum, probe.Video.SARDen, probe.Video.Codec, audioCodec, probe.Video.IsBT709(), len(probe.Chapters))
	} else {
		fmt.Printf("video:      %s (%.2fs)\n", r.VideoPath, r.Timeline.TotalDuration.Seconds())
	}
	fmt.Printf("subtitles:  %s, %s\n", r.SRTPath, r.VTTPath)
	fmt.Printf("transcript: %s\n", r.TranscriptPath)
	if rep != nil {
		fmt.Printf("review:     %s (sheet: %s)\n", filepath.Join(res.ReviewDir, "report.md"), filepath.Join(res.ReviewDir, rep.ContactSheet))
	} else {
		fmt.Printf("review:     skipped\n")
	}
}
