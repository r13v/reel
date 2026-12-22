package browser

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"

	"github.com/r13v/reel/internal/scene"
)

type mockRule struct {
	scene.Mock

	index       int
	body        []byte
	events      []scene.MockEvent
	contentType string
	fromAction  bool
	used        bool
}

type mockSet struct {
	mu    sync.Mutex
	rules []*mockRule
}

func newMockRule(m scene.Mock) (*mockRule, error) {
	r := &mockRule{Mock: m}
	var err error
	switch {
	case !m.JSON.IsZero():
		r.contentType = "application/json"
		r.body, err = m.EncodeJSON()
	case m.Body != nil:
		r.contentType = "text/plain; charset=utf-8"
		r.body = []byte(*m.Body)
	case m.File != "":
		r.contentType = mime.TypeByExtension(filepath.Ext(m.File))
		r.body, err = os.ReadFile(m.File)
	}
	if err == nil && m.Every != nil {
		r.contentType = "text/event-stream"
		r.events, err = m.Events(r.body)
	}
	if err != nil {
		return nil, fmt.Errorf("mock %s: %w", r, err)
	}
	return r, nil
}

func (r *mockRule) String() string {
	s := r.URL
	if r.Method != "" {
		s = strings.ToUpper(r.Method) + " " + s
	}
	if r.BodyContains != "" {
		s += fmt.Sprintf(" (bodyContains %q)", r.BodyContains)
	}
	return s
}

func (r *mockRule) matchesTarget(url, method string) bool {
	return (r.Method == "" || strings.EqualFold(r.Method, method)) && urlMatches(url, r.URL)
}

func (s *Session) addMock(m scene.Mock, fromAction bool) error {
	r, err := newMockRule(m)
	if err != nil {
		return err
	}
	r.fromAction = fromAction
	s.mocks.mu.Lock()
	defer s.mocks.mu.Unlock()
	r.index = len(s.mocks.rules)
	s.mocks.rules = append(s.mocks.rules, r)
	return nil
}

func (ms *mockSet) match(req *network.Request) *mockRule {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	body := requestBody(req)
	for _, r := range slices.Backward(ms.rules) {
		if r.matchesTarget(req.URL, req.Method) && strings.Contains(body, r.BodyContains) {
			r.used = true
			return r
		}
	}
	return nil
}

func (ms *mockSet) answersPreflight(url, method string) bool {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for _, r := range slices.Backward(ms.rules) {
		if !r.matchesTarget(url, method) {
			continue
		}
		if !r.Passthrough {
			return true
		}
		if r.BodyContains == "" {
			return false
		}
	}
	return false
}

func (ms *mockSet) unused(fromAction bool) []string {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	var out []string
	for _, r := range ms.rules {
		if !r.used && r.fromAction == fromAction {
			out = append(out, r.String())
		}
	}
	return out
}

func (s *Session) UnusedMocks() []string {
	return s.mocks.unused(false)
}

func (s *Session) checkActionMocks() error {
	if unused := s.mocks.unused(true); len(unused) > 0 {
		return fmt.Errorf("mock action was not used: no request matched %s before the end of the scene", strings.Join(unused, ", "))
	}
	return nil
}

func requestBody(req *network.Request) string {
	var b strings.Builder
	for _, e := range req.PostDataEntries {
		b.Write(e.Bytes)
	}
	return b.String()
}

func (s *Session) answerMock(ctx context.Context, e *fetch.EventRequestPaused) (bool, error) {
	if e.ResourceType == network.ResourceTypeDocument {
		return false, nil
	}
	origin := requestHeader(e.Request, "Origin")
	if method := requestHeader(e.Request, "Access-Control-Request-Method"); e.Request.Method == http.MethodOptions && method != "" {
		if !s.mocks.answersPreflight(e.Request.URL, method) {
			return false, nil
		}
		return true, fulfill(ctx, e.RequestID, http.StatusNoContent, nil, map[string]string{
			"Access-Control-Allow-Origin":      origin,
			"Access-Control-Allow-Credentials": "true",
			"Access-Control-Allow-Methods":     method,
			"Access-Control-Allow-Headers":     requestHeader(e.Request, "Access-Control-Request-Headers"),
		})
	}

	r := s.mocks.match(e.Request)
	if r == nil {
		return false, nil
	}
	if r.Delay != nil {
		if err := sleepCtx(ctx, r.Delay.Duration); err != nil {
			return true, err
		}
	}
	switch {
	case r.Passthrough:
		return false, nil
	case r.Abort:
		_, err := callBrowser(ctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: e.RequestID, ErrorReason: network.ErrorReasonFailed})
		return true, err
	case r.Every != nil:
		return true, s.streams.redirect(ctx, e.RequestID, r)
	}
	return true, fulfill(ctx, e.RequestID, cmp.Or(r.Status, http.StatusOK), r.body, r.responseHeaders(origin))
}

func (r *mockRule) responseHeaders(origin string) map[string]string {
	headers := map[string]string{}
	if r.contentType != "" {
		headers["Content-Type"] = r.contentType
	}
	if origin != "" {
		headers["Access-Control-Allow-Origin"] = origin
		headers["Access-Control-Allow-Credentials"] = "true"
		if names := slices.Collect(maps.Keys(r.Headers)); len(names) > 0 {
			headers["Access-Control-Expose-Headers"] = strings.Join(names, ", ")
		}
	}
	for name := range headers {
		if hasHeader(r.Headers, name) {
			delete(headers, name)
		}
	}
	maps.Copy(headers, r.Headers)
	return headers
}

func fulfill(ctx context.Context, id fetch.RequestID, status int, body []byte, headers map[string]string) error {
	_, err := callBrowser(ctx, fetch.FulfillRequest, fetch.FulfillRequestParams{
		RequestID:       id,
		ResponseCode:    int64(status),
		ResponseHeaders: withHeaders(nil, headers),
		Body:            body,
	})
	return err
}

func requestHeader(req *network.Request, name string) string {
	for k, v := range req.Headers {
		if strings.EqualFold(k, name) {
			return fmt.Sprint(v)
		}
	}
	return ""
}
