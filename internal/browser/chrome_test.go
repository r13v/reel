package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// TestDisablePasswordManager checks that the other settings of an existing profile stay.
func TestDisablePasswordManager(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Default", "Preferences")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"browser":{"window_placement":{"left":10}},"profile":{"exit_type":"Normal","password_manager_leak_detection":true},"ts":13412345678901234567}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := disablePasswordManager(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	want := `{"browser":{"window_placement":{"left":10}},"credentials_enable_service":false,"profile":{"exit_type":"Normal","password_manager_leak_detection":false},"ts":13412345678901234567}`
	if got != want {
		t.Fatalf("prefs:\n got %s\nwant %s", got, want)
	}
}

// TestChromeKeepsPasswordManagerOff checks that Chrome itself loads the preferences
// and does not reset them at start.
func TestChromeKeepsPasswordManagerOff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sess, err := Open(ctx, Options{Headless: true, ProfileDir: filepath.Join(t.TempDir(), "profile")})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	callCtx, callCancel := sess.bindContext(ctx)
	defer callCancel()
	if _, err := run(callCtx, longCDPTimeout, "Page.navigate", chromedp.Navigate("chrome://settings/passwords")); err != nil {
		t.Fatal(err)
	}
	await := true
	res, err := call(callCtx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression: `Promise.all(['credentials_enable_service', 'profile.password_manager_leak_detection']
			.map((n) => chrome.settingsPrivate.getPref(n).then((p) => n + '=' + p.value)))`,
		AwaitPromise:  &await,
		ReturnByValue: &await,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExceptionDetails != nil {
		t.Fatalf("read Chrome prefs: %s", res.ExceptionDetails.Text)
	}
	var got []string
	if err := json.Unmarshal(res.Result.Value, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"credentials_enable_service=false", "profile.password_manager_leak_detection=false"}
	if !slices.Equal(got, want) {
		t.Fatalf("Chrome prefs: got %v, want %v", got, want)
	}
}
