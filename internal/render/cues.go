package render

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/r13v/reel/internal/scene"
)

// Subtitle layout limits, as in the Netflix and BBC style guides: a player wraps a longer cue
// across the whole frame width and covers the bottom of the video.
const (
	maxLineChars = 42
	maxCueLines  = 2
)

// subtitleLineChars is the longest subtitle line for a video of the size of vp. Browsers draw
// cues at 5% of the video height, so a line holds about 36 characters per unit of the width to
// height ratio, which matters for a portrait video.
func subtitleLineChars(vp scene.Viewport) int {
	return min(maxLineChars, 36*vp.Width/vp.Height)
}

// cue is one subtitle: at most maxCueLines lines.
type cue struct {
	start, end time.Duration
	text       string // lines joined with "\n"
}

// subtitleCues splits the narration of each beat into cues and shares the audio time of the
// beat among them by character count, since TTS speaks at a steady pace.
func subtitleCues(tl Timeline, lineChars int) []cue {
	var cues []cue
	for _, beat := range tl.Beats {
		if beat.AudioDuration <= 0 {
			continue
		}
		chunks := splitCueText(strings.Fields(beat.Say), lineChars)
		total := 0
		for _, c := range chunks {
			total += textLen(c)
		}
		done := 0
		for _, c := range chunks {
			start := beat.AudioStart + beat.AudioDuration*time.Duration(done)/time.Duration(total)
			done += textLen(c)
			end := beat.AudioStart + beat.AudioDuration*time.Duration(done)/time.Duration(total)
			cues = append(cues, cue{start: start, end: end, text: strings.Join(breakLines(c, lineChars), "\n")})
		}
	}
	return cues
}

// splitCueText splits words into the fewest cues that fit. Among those splits it picks the one
// with the lowest cost: cues of about equal length that end where a phrase ends. A word longer
// than a line gets a cue of its own.
func splitCueText(words []string, lineChars int) [][]string {
	if len(words) == 0 {
		return nil
	}
	fit := make([][]bool, len(words)+1) // fit[i][j]: words[i:j] fit in one cue
	for i := range words {
		fit[i] = make([]bool, len(words)+1)
		for j := i + 1; j <= len(words); j++ {
			fit[i][j] = j == i+1 || breakLines(words[i:j], lineChars) != nil
		}
	}
	for n := (textLen(words) + maxCueLines*lineChars - 1) / (maxCueLines * lineChars); ; n++ {
		if cues := splitInto(words, n, fit); cues != nil {
			return cues
		}
	}
}

// splitInto returns the lowest-cost split of words into n cues that fit, or nil when there is none.
func splitInto(words []string, n int, fit [][]bool) [][]string {
	avg := float64(textLen(words)) / float64(n)
	// cost[k][j] is the cost of the best split of words[:j] into k cues; from[k][j] is where its last cue starts.
	cost := make([][]float64, n+1)
	from := make([][]int, n+1)
	for k := range cost {
		cost[k] = make([]float64, len(words)+1)
		from[k] = make([]int, len(words)+1)
		for j := range cost[k] {
			cost[k][j] = math.Inf(1)
		}
	}
	cost[0][0] = 0
	for k := 1; k <= n; k++ {
		for j := k; j <= len(words); j++ {
			for i := k - 1; i < j; i++ {
				if math.IsInf(cost[k-1][i], 1) || !fit[i][j] {
					continue
				}
				c := cost[k-1][i] + math.Abs(float64(textLen(words[i:j]))-avg)/2
				if j < len(words) {
					c += float64(breakCost(words[j-1]))
				}
				if c < cost[k][j] {
					cost[k][j], from[k][j] = c, i
				}
			}
		}
	}
	if math.IsInf(cost[n][len(words)], 1) {
		return nil
	}
	cues := make([][]string, n)
	for k, j := n, len(words); k > 0; k-- {
		cues[k-1] = words[from[k][j]:j]
		j = from[k][j]
	}
	return cues
}

// breakLines lays out a cue in at most maxCueLines lines of at most lineChars characters,
// balanced and broken where a phrase ends, or returns nil when the cue does not fit. One word
// is always one line.
func breakLines(words []string, lineChars int) []string {
	if len(words) == 1 || textLen(words) <= lineChars {
		return []string{strings.Join(words, " ")}
	}
	best, bestCost := 0, math.Inf(1)
	for i := 1; i < len(words); i++ {
		top, bottom := textLen(words[:i]), textLen(words[i:])
		if max(top, bottom) > lineChars {
			continue
		}
		if c := math.Abs(float64(top-bottom))/4 + float64(breakCost(words[i-1])); c < bestCost {
			best, bestCost = i, c
		}
	}
	if best == 0 {
		return nil
	}
	return []string{strings.Join(words[:best], " "), strings.Join(words[best:], " ")}
}

// breakCost is the cost, in characters of imbalance, of a cue or a line break after w: zero
// after a sentence, low after a clause, and high inside a phrase.
func breakCost(w string) int {
	end := strings.TrimRight(w, `"')]»”’`)
	switch {
	case strings.HasSuffix(end, ".") || strings.HasSuffix(end, "!") || strings.HasSuffix(end, "?") || strings.HasSuffix(end, "…"):
		return 0
	case strings.HasSuffix(end, ",") || strings.HasSuffix(end, ";") || strings.HasSuffix(end, ":") || w == "—" || w == "–":
		return 20
	default:
		return 60
	}
}

// textLen is the length in characters of words joined with spaces.
func textLen(words []string) int {
	n := len(words) - 1
	for _, w := range words {
		n += utf8.RuneCountInString(w)
	}
	return n
}
