package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

type Auth struct {
	Headers map[string]string
	Storage *StorageState
}

type StorageState struct {
	Cookies []storageCookie `json:"cookies"`
	Origins []storageOrigin `json:"origins"`
}

type storageCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite"`
}

type storageOrigin struct {
	Origin       string `json:"origin"`
	LocalStorage []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"localStorage"`
}

func ReadStorageState(path string) (*StorageState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read storage state: %w", err)
	}
	var st StorageState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("parse storage state %s: %w", path, err)
	}
	for _, o := range st.Origins {
		if u, err := url.Parse(o.Origin); err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("storage state %s: origin %q is not a URL origin such as https://example.com", path, o.Origin)
		}
	}
	return &st, nil
}

const storageSeedPath = "/__reel_storage__"

const storageSeedPage = "<!doctype html><title>reel</title>"

func (s *Session) setupNetwork(ctx context.Context, sc *scene.Scene) error {
	for _, m := range sc.Mock {
		if err := s.addMock(m, false); err != nil {
			return err
		}
	}
	a := s.auth
	if a == nil {
		a = &Auth{}
	}
	var patterns []*fetch.RequestPattern
	if len(a.Headers) > 0 {
		p, err := headerPattern(s.baseURL)
		if err != nil {
			return err
		}
		s.headerPrefix = strings.TrimSuffix(p, "*")
		patterns = []*fetch.RequestPattern{{URLPattern: p}}
	}
	if mocks := sc.AllMocks(); len(mocks) > 0 {
		patterns = []*fetch.RequestPattern{{URLPattern: "*"}}
		if slices.ContainsFunc(mocks, func(m scene.Mock) bool { return m.Every != nil }) {
			if err := s.startMockStreams(ctx); err != nil {
				return err
			}
		}
	}

	seeds := map[string]bool{}
	setupPatterns := patterns
	if a.Storage != nil {
		for _, o := range a.Storage.Origins {
			if len(o.LocalStorage) > 0 {
				seed := strings.TrimSuffix(o.Origin, "/") + storageSeedPath
				seeds[seed] = true
				setupPatterns = append(setupPatterns, &fetch.RequestPattern{URLPattern: seed})
			}
		}
	}

	if len(setupPatterns) > 0 {
		if err := s.interceptRequests(setupPatterns, seeds); err != nil { //nolint:contextcheck // the interception lives as long as the session
			return err
		}
	}
	if a.Storage != nil {
		if err := s.setStorage(ctx, a.Storage); err != nil {
			return err
		}
	}
	if len(seeds) > 0 {
		if err := s.setInterceptPatterns(patterns); err != nil {
			return fmt.Errorf("auth: end the localStorage setup: %w", err)
		}
	}
	return nil
}

func (s *Session) interceptRequests(patterns []*fetch.RequestPattern, seeds map[string]bool) error {
	browserCtx := s.tabs[0].ctx
	if err := chromedp.ListenBrowser(browserCtx, func(ev any) {
		if e, ok := ev.(*fetch.EventRequestPaused); ok {
			go s.answerPaused(browserCtx, e, seeds[e.Request.URL])
		}
	}); err != nil {
		return fmt.Errorf("listen for paused requests: %w", err)
	}
	if err := s.setInterceptPatterns(patterns); err != nil {
		return fmt.Errorf("enable request interception: %w", err)
	}
	return nil
}

func (s *Session) setInterceptPatterns(patterns []*fetch.RequestPattern) error {
	var err error
	if len(patterns) > 0 {
		_, err = callBrowser(s.tabs[0].ctx, fetch.Enable, fetch.EnableParams{Patterns: patterns})
	} else {
		_, err = callBrowser(s.tabs[0].ctx, fetch.Disable, cdp.Empty{})
	}
	return err
}

func (s *Session) answerPaused(ctx context.Context, e *fetch.EventRequestPaused, seed bool) {
	var err error
	if seed {
		err = fulfill(ctx, e.RequestID, 200, []byte(storageSeedPage), map[string]string{"Content-Type": "text/html"})
	} else {
		var answered bool
		if answered, err = s.answerMock(ctx, e); !answered {
			err = s.continueRequest(ctx, e)
		}
	}
	if err != nil && !strings.Contains(err.Error(), "Invalid InterceptionId") {
		s.watch.add(&s.watch.responses, fmt.Sprintf("answer the paused request %s: %v", e.Request.URL, err))
	}
}

func (s *Session) continueRequest(ctx context.Context, e *fetch.EventRequestPaused) error {
	params := fetch.ContinueRequestParams{RequestID: e.RequestID}
	if s.headerPrefix != "" && strings.HasPrefix(e.Request.URL, s.headerPrefix) {
		params.Headers = withHeaders(e.Request.Headers, s.auth.Headers)
	}
	_, err := callBrowser(ctx, fetch.ContinueRequest, params)
	return err
}

func withHeaders(req network.Headers, extra map[string]string) []*fetch.HeaderEntry {
	out := make([]*fetch.HeaderEntry, 0, len(req)+len(extra))
	for name, v := range req {
		if hasHeader(extra, name) {
			continue
		}
		out = append(out, &fetch.HeaderEntry{Name: name, Value: fmt.Sprint(v)})
	}
	for name, v := range extra {
		out = append(out, &fetch.HeaderEntry{Name: name, Value: v})
	}
	return out
}

func hasHeader(headers map[string]string, name string) bool {
	for k := range headers {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func (s *Session) setStorage(ctx context.Context, st *StorageState) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if len(st.Cookies) > 0 {
		cookies := make([]*network.CookieParam, 0, len(st.Cookies))
		for _, c := range st.Cookies {
			p := &network.CookieParam{
				Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path,
				Secure: c.Secure, HTTPOnly: c.HTTPOnly, SameSite: network.CookieSameSite(c.SameSite),
			}
			if c.Expires > 0 {
				p.Expires = cdp.TimeSinceEpoch(c.Expires)
			}
			cookies = append(cookies, p)
		}
		if _, err := call(callCtx, network.SetCookies, network.SetCookiesParams{Cookies: cookies}); err != nil {
			return fmt.Errorf("auth: set the cookies of the storage state: %w", err)
		}
	}
	for _, o := range st.Origins {
		if len(o.LocalStorage) == 0 {
			continue
		}
		seed := strings.TrimSuffix(o.Origin, "/") + storageSeedPath
		if _, err := run(callCtx, longCDPTimeout, "Page.navigate", chromedp.Navigate(seed)); err != nil {
			return fmt.Errorf("auth: open %s to set its localStorage: %w", o.Origin, err)
		}
		items, err := json.Marshal(o.LocalStorage)
		if err != nil {
			return err
		}
		if _, err := run(callCtx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[any](
			"for (const {name, value} of "+string(items)+") localStorage.setItem(name, value)",
		)); err != nil {
			return fmt.Errorf("auth: set the localStorage of %s: %w", o.Origin, err)
		}
	}
	return nil
}

func headerPattern(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("auth: invalid scene url: %w", err)
	}
	return canonicalOrigin(u) + "/*", nil
}

func canonicalOrigin(u *url.URL) string {
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" && port != map[string]string{"http": "80", "https": "443"}[scheme] {
		host += ":" + port
	}
	return scheme + "://" + host
}
