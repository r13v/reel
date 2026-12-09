package render

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// WriteSRT writes SubRip subtitles timed to each spoken beat.
func WriteSRT(tl Timeline, path string) error {
	var b strings.Builder
	idx := 1
	for _, beat := range tl.Beats {
		cueText := normalizeCueText(beat.Say)
		if cueText == "" || beat.AudioDuration <= 0 {
			continue
		}
		end := beat.AudioStart + beat.AudioDuration
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n",
			idx,
			formatSubTime(beat.AudioStart, ','),
			formatSubTime(end, ','),
			cueText,
		)
		idx++
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

// WriteVTT writes WebVTT subtitles timed to each spoken beat.
func WriteVTT(tl Timeline, path string) error {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, beat := range tl.Beats {
		cueText := normalizeCueText(beat.Say)
		if cueText == "" || beat.AudioDuration <= 0 {
			continue
		}
		end := beat.AudioStart + beat.AudioDuration
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n",
			formatSubTime(beat.AudioStart, '.'),
			formatSubTime(end, '.'),
			cueText,
		)
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func normalizeCueText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// WriteTranscript writes a Markdown transcript with chapter headings and beat timestamps.
func WriteTranscript(tl Timeline, title, path string) error {
	var b strings.Builder
	if title == "" {
		title = "Transcript"
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "Total duration: %s\n\n", formatShortTime(tl.TotalDuration))

	wroteBullet := false
	for _, beat := range tl.Beats {
		if beat.Chapter != "" {
			if wroteBullet {
				b.WriteByte('\n')
				wroteBullet = false
			}
			fmt.Fprintf(&b, "## %s\n\n", beat.Chapter)
		}
		if beat.Say == "" {
			continue
		}
		end := beat.AudioStart + beat.AudioDuration
		fmt.Fprintf(&b, "- `[%s - %s]` %s\n",
			formatShortTime(beat.AudioStart),
			formatShortTime(end),
			beat.Say,
		)
		wroteBullet = true
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

// FormatFFMetadata renders an FFMETADATA1 chapter file for ffmpeg muxing.
func FormatFFMetadata(tl Timeline) string {
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	for _, ch := range tl.Chapters {
		startMS := ch.Start.Milliseconds()
		endMS := ch.End.Milliseconds()
		if endMS <= startMS {
			endMS = startMS + 1
		}
		fmt.Fprintf(&b, "\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n",
			startMS, endMS, escapeFFMetadata(ch.Title))
	}
	return b.String()
}

func escapeFFMetadata(s string) string {
	r := strings.NewReplacer(
		"\\", "\\\\",
		"=", "\\=",
		";", "\\;",
		"#", "\\#",
		"\n", "\\\n",
	)
	return r.Replace(s)
}

func formatSubTime(d time.Duration, msSep byte) string {
	if d < 0 {
		d = 0
	}
	totalMS := d.Milliseconds()
	ms := totalMS % 1000
	totalSec := totalMS / 1000
	sec := totalSec % 60
	totalMin := totalSec / 60
	mins := totalMin % 60
	hr := totalMin / 60
	return fmt.Sprintf("%02d:%02d:%02d%c%03d", hr, mins, sec, msSep, ms)
}

func formatShortTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMS := d.Milliseconds()
	ms := totalMS % 1000
	totalSec := totalMS / 1000
	sec := totalSec % 60
	mins := totalSec / 60
	return fmt.Sprintf("%02d:%02d.%03d", mins, sec, ms)
}
