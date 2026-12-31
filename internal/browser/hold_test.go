package browser

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/r13v/reel/internal/scene"
)

func TestBeatHoldsUntilItsOverlaysAreRead(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": `<!doctype html><button>Go</button>`})
	button := scene.Locator{Text: "Go"}
	click := scene.Action{Click: &scene.PointerAction{Locator: button}}
	sc := &scene.Scene{URL: base, Beats: []scene.Beat{
		{Do: []scene.Action{click}, Callout: &scene.Callout{Text: "The badge shows the saved view", Target: &button}},
		{Do: []scene.Action{click}, Camera: &scene.Camera{Zoom: &scene.Zoom{Locator: button}}},
		{Do: []scene.Action{click}},
	}}
	caps, err := sess.RecordScene(ctx, sc, make([]time.Duration, len(sc.Beats)), filepath.Join(t.TempDir(), "frames"))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []time.Duration{1700 * time.Millisecond, 1400 * time.Millisecond} {
		if got := caps[i].ActualDuration - caps[i].ActionsDoneAt; got < want {
			t.Errorf("beat %d ends %v after its actions, want at least %v", i, got, want)
		}
	}
	if got := caps[2].ActualDuration - caps[2].ActionsDoneAt; got > time.Second {
		t.Errorf("a beat without overlays ends %v after its actions, want no hold", got)
	}
}
