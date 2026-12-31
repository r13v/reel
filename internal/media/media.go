package media

import "time"

type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func (r Rect) Center() (float64, float64) {
	return r.X + r.W/2, r.Y + r.H/2
}

type Frame struct {
	Path      string
	Timestamp float64
}

type ActionMark struct {
	Kind   string
	Target string
	Input  time.Duration
	End    time.Duration
}

type BeatCapture struct {
	Index          int
	IsSlide        bool
	TargetDuration time.Duration
	ActualDuration time.Duration
	ActionsDoneAt  time.Duration
	Actions        []ActionMark
	Frames         []Frame
	ZoomRect       *Rect
	HighlightRect  *Rect
	DimRect        *Rect
	CalloutRect    *Rect
}
