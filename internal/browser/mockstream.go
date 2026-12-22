package browser

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/fetch"
)

type mockStreams struct {
	url    string
	server *http.Server
}

func (s *Session) startMockStreams(ctx context.Context) error {
	base, err := url.Parse(s.baseURL)
	if err != nil {
		return fmt.Errorf("mock: invalid scene url: %w", err)
	}
	if strings.HasPrefix(strings.ToLower(base.Scheme), "http") {
		if _, err := callBrowser(s.tabs[0].ctx, browser.SetPermission, browser.SetPermissionParams{ //nolint:contextcheck // the permission lives as long as the session
			Permission: &browser.PermissionDescriptor{Name: "loopback-network"},
			Setting:    browser.PermissionSettingGranted,
			Origin:     canonicalOrigin(base),
		}); err != nil {
			return fmt.Errorf("mock.every: let %s reach the stream server of reel (needs Chrome 145+): %w", canonicalOrigin(base), err)
		}
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("mock.every: start the stream server: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/{rule}/{request}", s.streamMock)
	s.streams = &mockStreams{
		url:    "http://" + ln.Addr().String(),
		server: &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second},
	}
	go func() { _ = s.streams.server.Serve(ln) }()
	return nil
}

func (st *mockStreams) redirect(ctx context.Context, id fetch.RequestID, r *mockRule) error {
	_, err := callBrowser(ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{
		RequestID: id,
		URL:       fmt.Sprintf("%s/%d/%s", st.url, r.index, url.PathEscape(string(id))),
	})
	return err
}

func (s *Session) streamMock(w http.ResponseWriter, req *http.Request) {
	r := s.mocks.streamRule(req.PathValue("rule"))
	if r == nil {
		http.NotFound(w, req)
		return
	}
	for name, value := range r.responseHeaders(req.Header.Get("Origin")) {
		w.Header().Set(name, value)
	}
	w.WriteHeader(cmp.Or(r.Status, http.StatusOK))
	out := http.NewResponseController(w)
	_ = out.Flush()
	for _, ev := range r.events {
		if sleepCtx(req.Context(), ev.Wait) != nil {
			return
		}
		if _, err := io.WriteString(w, ev.Text); err != nil {
			return
		}
		_ = out.Flush()
	}
}

func (ms *mockSet) streamRule(index string) *mockRule {
	i, err := strconv.Atoi(index)
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if err != nil || i < 0 || i >= len(ms.rules) || ms.rules[i].Every == nil {
		return nil
	}
	return ms.rules[i]
}
