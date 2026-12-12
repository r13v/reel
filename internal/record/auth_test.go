package record

import (
	"strings"
	"testing"

	"github.com/r13v/reel/internal/scene"
)

func TestSceneAuthExpandsHeaderVars(t *testing.T) {
	t.Setenv("REEL_CONFIG_PATH", t.TempDir()+"/config.yaml")
	t.Setenv("REEL_TEST_TOKEN", "s3cret")
	sc := &scene.Scene{Dir: t.TempDir(), Auth: &scene.Auth{Headers: map[string]string{
		"Authorization": "Bearer ${REEL_TEST_TOKEN}",
		"X-Literal":     "$HOME stays",
	}}}
	auth, err := sceneAuth(sc)
	if err != nil {
		t.Fatal(err)
	}
	if got := auth.Headers["Authorization"]; got != "Bearer s3cret" {
		t.Errorf("Authorization = %q", got)
	}
	if got := auth.Headers["X-Literal"]; got != "$HOME stays" {
		t.Errorf("X-Literal = %q, want only ${VAR} expanded", got)
	}

	sc.Auth.Headers = map[string]string{"Authorization": "Bearer ${REEL_TEST_MISSING}"}
	if _, err := sceneAuth(sc); err == nil || !strings.Contains(err.Error(), "auth.headers.Authorization: REEL_TEST_MISSING is not set") {
		t.Fatalf("missing variable: got %v", err)
	}
}

func TestSceneAuthRejectsBadHeaderValue(t *testing.T) {
	t.Setenv("REEL_CONFIG_PATH", t.TempDir()+"/config.yaml")
	t.Setenv("REEL_TEST_TOKEN", "abc\r\nX-Evil: 1")
	sc := &scene.Scene{Dir: t.TempDir(), Auth: &scene.Auth{Headers: map[string]string{"Authorization": "Bearer ${REEL_TEST_TOKEN}"}}}
	_, err := sceneAuth(sc)
	if err == nil || !strings.Contains(err.Error(), "auth.headers.Authorization: the value has a line break or another control character") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "abc") {
		t.Fatalf("the error shows the value: %v", err)
	}
}
