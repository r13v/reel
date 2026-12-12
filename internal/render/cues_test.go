package render

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/r13v/reel/internal/scene"
)

func TestSplitCueText(t *testing.T) {
	tests := []struct {
		name string
		say  string
		want []string // cues, lines joined with "|"
	}{
		{
			name: "two lines break after a sentence",
			say:  "Filter to open tasks with one click. Then save it. Done.",
			want: []string{"Filter to open tasks with one click.|Then save it. Done."},
		},
		{
			name: "cue ends with a sentence",
			say:  "Pick the open tasks of this release. Then save the view so that the whole team can reuse it later.",
			want: []string{"Pick the open tasks of this release.", "Then save the view so that the|whole team can reuse it later."},
		},
		{
			name: "long sentence splits after clauses",
			say:  "Now we open the save dialog, type a name for the new view, and move focus between the fields with the keyboard so the team can reuse it later.",
			want: []string{
				"Now we open the save dialog,|type a name for the new view,",
				"and move focus between the fields with the|keyboard so the team can reuse it later.",
			},
		},
		{
			name: "characters, not bytes",
			say:  "Сейчас мы откроем диалог сохранения и введём имя.",
			want: []string{"Сейчас мы откроем диалог|сохранения и введём имя."},
		},
		{
			name: "word longer than a line",
			say:  "Open https://example.com/a/very/long/path/that/does/not/fit/on/one/line now",
			want: []string{"Open", "https://example.com/a/very/long/path/that/does/not/fit/on/one/line", "now"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, c := range splitCueText(strings.Fields(tc.say), maxLineChars) {
				got = append(got, strings.Join(breakLines(c, maxLineChars), "|"))
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("cues:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestSplitCueTextFitsEveryCue(t *testing.T) {
	say := "The quick setup takes a minute: install the binary, run reel status to check Chrome and ffmpeg, " +
		"configure a voice provider in your own terminal, and record the first scene. Saved views keep recurring " +
		"filters one click away. Next, we look at chapters, subtitles, and the review report that reel writes after every recording."
	words := strings.Fields(say)
	cues := splitCueText(words, maxLineChars)
	if fewest := (textLen(words) + 83) / 84; len(cues) > fewest+1 {
		t.Fatalf("%d cues, want about %d", len(cues), fewest)
	}
	var joined []string
	for _, c := range cues {
		lines := breakLines(c, maxLineChars)
		if len(lines) == 0 || len(lines) > maxCueLines {
			t.Fatalf("cue %q has %d lines", c, len(lines))
		}
		for _, l := range lines {
			if utf8.RuneCountInString(l) > maxLineChars {
				t.Fatalf("line %q is longer than %d characters", l, maxLineChars)
			}
		}
		joined = append(joined, c...)
	}
	if strings.Join(joined, " ") != strings.Join(words, " ") {
		t.Fatalf("cues lost or reordered words: %q", joined)
	}
}

func TestSubtitleCuesShareBeatTime(t *testing.T) {
	tl := Timeline{Beats: []BeatTiming{
		{Say: "Silent slide."},
		{
			Say:           "Now we open the save dialog, type a name for the new view, and move focus between the fields with the keyboard so the team can reuse it later.",
			AudioStart:    2 * time.Second,
			AudioDuration: 7 * time.Second,
		},
	}}
	cues := subtitleCues(tl, maxLineChars)
	if len(cues) != 2 {
		t.Fatalf("got %d cues, want 2", len(cues))
	}
	if cues[0].start != 2*time.Second || cues[0].end != cues[1].start || cues[1].end != 9*time.Second {
		t.Fatalf("cue times %v-%v, %v-%v; want 2s to 9s with no gap", cues[0].start, cues[0].end, cues[1].start, cues[1].end)
	}
	d0, d1 := cues[0].end-cues[0].start, cues[1].end-cues[1].start
	n0, n1 := utf8.RuneCountInString(strings.ReplaceAll(cues[0].text, "\n", " ")), utf8.RuneCountInString(strings.ReplaceAll(cues[1].text, "\n", " "))
	if diff := d0*time.Duration(n1) - d1*time.Duration(n0); diff.Abs() > time.Duration(n0+n1)*time.Millisecond {
		t.Fatalf("cue durations %v and %v are not in proportion to %d and %d characters", d0, d1, n0, n1)
	}
}

func TestSubtitleLineCharsFollowsVideoShape(t *testing.T) {
	phone := scene.Viewport{Width: 393, Height: 659} // iPhone 15
	if got := subtitleLineChars(scene.DesktopViewport); got != maxLineChars {
		t.Fatalf("desktop line = %d characters, want %d", got, maxLineChars)
	}
	if got := subtitleLineChars(phone); got < 18 || got > 24 {
		t.Fatalf("portrait phone line = %d characters, want about 21", got)
	}
}
