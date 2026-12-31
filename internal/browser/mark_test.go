package browser

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/r13v/reel/internal/scene"
)

func TestActionMarksExcludeSkippedTime(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": `<!doctype html><button>Go</button>`})
	pause := func(d time.Duration) scene.Action { return scene.Action{Pause: dur(d)} }
	sc := &scene.Scene{URL: base, Beats: []scene.Beat{{Do: []scene.Action{
		click("Go"),
		{Skip: []scene.Action{pause(1500 * time.Millisecond), click("Go")}},
		pause(300 * time.Millisecond),
		{Key: "Enter"},
	}}}}
	caps, err := sess.RecordScene(ctx, sc, make([]time.Duration, 1), filepath.Join(t.TempDir(), "frames"))
	if err != nil {
		t.Fatal(err)
	}
	marks := caps[0].Actions
	if len(marks) != 2 || marks[0].Kind != "click" || marks[0].Target != `{role="button", name="Go"}` || marks[1].Kind != "key" {
		t.Fatalf("marks = %+v, want the click and the key outside skip", marks)
	}
	if marks[0].Input < 300*time.Millisecond {
		t.Errorf("click input at %v, want the press after the cursor move", marks[0].Input)
	}
	if gap := marks[1].Input - marks[0].End; gap < 300*time.Millisecond || gap > 1200*time.Millisecond {
		t.Errorf("key input %v after the click, want the skipped 1.5s left out", gap)
	}
	if end := marks[1].End; end > caps[0].ActualDuration {
		t.Errorf("last action ends at %v, after the beat end %v", end, caps[0].ActualDuration)
	}
}

func TestActionMarksWithoutAPressStartAtTheChange(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": `<!doctype html><body style="height:4000px">
<div style="height:600px"></div><select><option>One</option><option>Two</option></select><input type="range">`})
	css := func(sel string) scene.Locator { return scene.Locator{CSS: sel} }
	away := scene.Action{Move: &scene.MoveAction{X: f64(1800), Y: f64(50)}}
	sc := &scene.Scene{URL: base, Beats: []scene.Beat{{Do: []scene.Action{
		away,
		{Select: &scene.SelectAction{In: css("select"), Label: "Two"}},
		away,
		{Fill: &scene.FillAction{Into: css("[type=range]"), Text: "70"}},
		away,
		{Hover: &scene.PointerAction{Locator: css("select")}},
		away,
		{Wheel: &scene.WheelAction{Locator: css("select"), DY: 20}},
	}}}}
	caps, err := sess.RecordScene(ctx, sc, make([]time.Duration, 1), filepath.Join(t.TempDir(), "frames"))
	if err != nil {
		t.Fatal(err)
	}
	marks := caps[0].Actions
	if len(marks) != 8 {
		t.Fatalf("got %d marks, want 8: %+v", len(marks), marks)
	}
	for i := 1; i < len(marks); i += 2 {
		if gap := marks[i].Input - marks[i-1].End; gap < 300*time.Millisecond {
			t.Errorf("%s input %v after the previous action, want it after the cursor move", marks[i].Kind, gap)
		}
	}
}
