package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// Auth is the auth state of a scene, ready for the browser: no ${VAR} is left in the header
// values. reel never prints the header values or the cookies.
type Auth struct {
	Headers map[string]string
	Storage *StorageState
}

// StorageState is the content of a Playwright storage state file.
type StorageState struct {
	Cookies []storageCookie `json:"cookies"`
	Origins []storageOrigin `json:"origins"`
}

type storageCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"` // seconds since the epoch; -1 for a session cookie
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

// ReadStorageState reads a Playwright storage state file.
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

// storageSeedPath is the path of the empty page of an origin on which reel writes the
// localStorage of the storage state. The Fetch domain answers its request, so the server never
// gets it.
const storageSeedPath = "/__reel_storage__"

const storageSeedPage = "<!doctype html><title>reel</title>"

// applyAuth sets the auth state of the scene before its first navigation. The headers go on the
// requests of every tab to the origin of the scene url, through the Fetch domain of the browser.
func (s *Session) applyAuth(ctx context.Context) error {
	a := s.auth
	if a == nil {
		return nil
	}
	var headerPatterns []*fetch.RequestPattern
	if len(a.Headers) > 0 {
		p, err := headerPattern(s.baseURL)
		if err != nil {
			return err
		}
		headerPatterns = []*fetch.RequestPattern{{URLPattern: p}}
	}
	seeds := map[string]bool{}
	patterns := headerPatterns
	if a.Storage != nil {
		for _, o := range a.Storage.Origins {
			if len(o.LocalStorage) > 0 {
				seed := strings.TrimSuffix(o.Origin, "/") + storageSeedPath
				seeds[seed] = true
				patterns = append(patterns, &fetch.RequestPattern{URLPattern: seed})
			}
		}
	}

	if len(patterns) > 0 {
		if err := s.interceptRequests(patterns, seeds); err != nil { //nolint:contextcheck // the interception lives as long as the session
			return err
		}
	}
	if a.Storage != nil {
		if err := s.setStorage(ctx, a.Storage); err != nil {
			return err
		}
	}
	if len(seeds) > 0 {
		// The seed pages are done; only the headers stay.
		if err := s.setInterceptPatterns(headerPatterns); err != nil {
			return fmt.Errorf("auth: end the localStorage setup: %w", err)
		}
	}
	return nil
}

// interceptRequests pauses the requests that match patterns, in every tab, and answers them:
// a seed URL with the empty seed page, any other with the auth headers.
func (s *Session) interceptRequests(patterns []*fetch.RequestPattern, seeds map[string]bool) error {
	browserCtx := s.tabs[0].ctx
	if err := chromedp.ListenBrowser(browserCtx, func(ev any) {
		if e, ok := ev.(*fetch.EventRequestPaused); ok {
			// The listener runs on the goroutine that reads CDP messages, so it must not wait
			// for the reply of a command.
			go s.answerPaused(browserCtx, e, seeds[e.Request.URL])
		}
	}); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if err := s.setInterceptPatterns(patterns); err != nil {
		return fmt.Errorf("auth: enable request interception: %w", err)
	}
	return nil
}

// setInterceptPatterns makes the Fetch domain of the browser pause the requests that match
// patterns, or none.
func (s *Session) setInterceptPatterns(patterns []*fetch.RequestPattern) error {
	var err error
	if len(patterns) > 0 {
		_, err = callBrowser(s.tabs[0].ctx, fetch.Enable, fetch.EnableParams{Patterns: patterns})
	} else {
		_, err = callBrowser(s.tabs[0].ctx, fetch.Disable, cdp.Empty{})
	}
	return err
}

// answerPaused answers a request that the Fetch domain paused: with the empty seed page, or by
// sending it on with the auth headers.
func (s *Session) answerPaused(ctx context.Context, e *fetch.EventRequestPaused, seed bool) {
	var err error
	if seed {
		_, err = callBrowser(ctx, fetch.FulfillRequest, fetch.FulfillRequestParams{
			RequestID:       e.RequestID,
			ResponseCode:    200,
			ResponseHeaders: []*fetch.HeaderEntry{{Name: "Content-Type", Value: "text/html"}},
			Body:            []byte(storageSeedPage),
		})
	} else {
		_, err = callBrowser(ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{
			RequestID: e.RequestID,
			Headers:   withHeaders(e.Request.Headers, s.auth.Headers),
		})
	}
	if err != nil {
		s.watch.add(&s.watch.responses, fmt.Sprintf("auth: answer the paused request %s: %v", e.Request.URL, err))
	}
}

// withHeaders returns the headers of a request with the values of extra, which replace the
// headers of the same name.
func withHeaders(req network.Headers, extra map[string]string) []*fetch.HeaderEntry {
	out := make([]*fetch.HeaderEntry, 0, len(req)+len(extra))
	for name, v := range req {
		if _, ok := lookupFold(extra, name); ok {
			continue
		}
		out = append(out, &fetch.HeaderEntry{Name: name, Value: fmt.Sprint(v)})
	}
	for name, v := range extra {
		out = append(out, &fetch.HeaderEntry{Name: name, Value: v})
	}
	return out
}

func lookupFold(m map[string]string, key string) (string, bool) {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return "", false
}

// setStorage sets the cookies of st, and writes the localStorage of each origin on the empty
// seed page of that origin.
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

// headerPattern returns the Fetch URL pattern of the origin of rawURL. Chrome matches the
// pattern against canonical URLs, so the scheme and the host are in lower case and a default
// port is left out.
func headerPattern(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("auth: invalid scene url: %w", err)
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6
	}
	if port := u.Port(); port != "" && port != map[string]string{"http": "80", "https": "443"}[scheme] {
		host += ":" + port
	}
	return scheme + "://" + host + "/*", nil
}
