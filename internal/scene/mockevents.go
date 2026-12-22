package scene

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type MockEvent struct {
	Wait time.Duration
	Text string
}

var eventDelayLine = regexp.MustCompile(`(?m)^:[ \t]*delay\b(.*)\n?`)

func (m Mock) Events(body []byte) ([]MockEvent, error) {
	if m.Every == nil {
		if line := eventDelayLine.Find(body); line != nil {
			return nil, fmt.Errorf("%q needs every in the mock rule", strings.TrimSpace(string(line)))
		}
		return nil, nil
	}
	var events []MockEvent
	for block := range strings.SplitSeq(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n\n") {
		block = strings.Trim(block, "\n")
		if block == "" {
			continue
		}
		ev := MockEvent{Wait: m.Every.Duration}
		if len(events) == 0 {
			ev.Wait = 0
		}
		delays := eventDelayLine.FindAllStringSubmatch(block, -1)
		if len(delays) > 1 {
			return nil, fmt.Errorf("an event has more than one delay line: %q", block)
		}
		if len(delays) == 1 {
			wait, err := time.ParseDuration(strings.TrimSpace(delays[0][1]))
			if err != nil || wait < 0 {
				return nil, fmt.Errorf("invalid delay line %q: write it like \": delay 400ms\"", strings.TrimSpace(delays[0][0]))
			}
			ev.Wait = wait
			block = strings.TrimSuffix(eventDelayLine.ReplaceAllString(block, ""), "\n")
			if block == "" {
				return nil, fmt.Errorf("the delay line %q has no event: remove the empty line after it", strings.TrimSpace(delays[0][0]))
			}
		}
		ev.Text = block + "\n\n"
		events = append(events, ev)
	}
	if len(events) == 0 {
		return nil, errors.New("every needs at least one event")
	}
	return events, nil
}
