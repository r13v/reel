package render

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/r13v/reel/internal/scene"
)

const (
	maxLineChars = 42
	maxCueLines  = 2
)

func subtitleLineChars(vp scene.Viewport) int {
	return min(maxLineChars, 36*vp.Width/vp.Height)
}

type cue struct {
	start, end time.Duration
	text       string
}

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

func splitCueText(words []string, lineChars int) [][]string {
	if len(words) == 0 {
		return nil
	}
	fit := make([][]bool, len(words)+1)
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

func splitInto(words []string, n int, fit [][]bool) [][]string {
	avg := float64(textLen(words)) / float64(n)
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

func textLen(words []string) int {
	n := len(words) - 1
	for _, w := range words {
		n += utf8.RuneCountInString(w)
	}
	return n
}
