package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

// pageLogLimit is how many recent entries of each kind the fail report keeps.
const pageLogLimit = 50

// pageWatch follows the events of the recorded tab. It answers native JavaScript dialogs,
// because an open dialog blocks every CDP call to the page, and it keeps the recent
// console errors, uncaught exceptions, and failed responses for the fail report.
type pageWatch struct {
	mu         sync.Mutex
	handlers   []scene.DialogAction // armed by dialog actions, answered in order
	dialogErr  error
	console    []string
	exceptions []string
	responses  []string
	seen       []seenResponse // every response, for wait.response
}

func (s *Session) startPageWatch(tabCtx context.Context) error {
	w := s.watch
	return chromedp.Listen(tabCtx, func(ev any) {
		switch e := ev.(type) {
		case *page.EventJavascriptDialogOpening:
			params := w.answerDialog(e)
			// The listener runs on the goroutine that reads CDP messages, so it must not wait
			// for the reply of a command.
			go func() {
				if _, err := call(tabCtx, page.HandleJavaScriptDialog, params); err != nil {
					w.setDialogErr(fmt.Errorf("answer %s dialog %q: %w", e.Type, e.Message, err))
				}
			}()
		case *cdpruntime.EventConsoleAPICalled:
			if e.Type == cdpruntime.ConsoleAPICalledTypeError {
				w.add(&w.console, formatConsoleArgs(e.Args))
			}
		case *cdpruntime.EventExceptionThrown:
			w.add(&w.exceptions, formatException(e.ExceptionDetails))
		case *network.EventResponseReceived:
			w.addSeen(seenResponse{url: e.Response.URL, status: e.Response.Status, at: time.Now()})
			if e.Response.Status >= 400 {
				w.add(&w.responses, fmt.Sprintf("%d %s", e.Response.Status, e.Response.URL))
			}
		}
	})
}

// answerDialog consumes the first armed dialog action, or records the dialog as unexpected and dismisses it.
func (w *pageWatch) answerDialog(e *page.EventJavascriptDialogOpening) page.HandleJavaScriptDialogParams {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.handlers) > 0 {
		h := w.handlers[0]
		w.handlers = w.handlers[1:]
		params := page.HandleJavaScriptDialogParams{Accept: h.Accept}
		if h.Text != nil {
			params.PromptText = *h.Text
		}
		return params
	}
	w.setDialogErrLocked(fmt.Errorf("unexpected %s dialog: %q (add a dialog action before the step that opens it)", e.Type, e.Message))
	return page.HandleJavaScriptDialogParams{Accept: false}
}

func (w *pageWatch) armDialog(d scene.DialogAction) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.handlers = append(w.handlers, d)
}

func (w *pageWatch) setDialogErr(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.setDialogErrLocked(err)
}

// setDialogErrLocked keeps the first dialog error until takeDialogErr reads it.
func (w *pageWatch) setDialogErrLocked(err error) {
	if w.dialogErr == nil {
		w.dialogErr = err
	}
}

// takeDialogErr returns and clears the error of an unexpected dialog.
func (w *pageWatch) takeDialogErr() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	err := w.dialogErr
	w.dialogErr = nil
	return err
}

// endDialogScope ends a beat or the setup: an unexpected dialog or an unused dialog action fails it.
func (w *pageWatch) endDialogScope() error {
	if err := w.takeDialogErr(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.handlers) > 0 {
		w.handlers = nil
		return errors.New("dialog action was not used: no dialog opened before the end of the beat or setup")
	}
	return nil
}

func (w *pageWatch) add(list *[]string, entry string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(*list) == pageLogLimit {
		*list = (*list)[1:]
	}
	*list = append(*list, entry)
}

// logs returns copies of the recent console errors, exceptions, and failed responses.
func (w *pageWatch) logs() (console, exceptions, responses []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.console...), append([]string(nil), w.exceptions...), append([]string(nil), w.responses...)
}

func formatConsoleArgs(args []*cdpruntime.RemoteObject) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		parts = append(parts, formatRemoteObject(a))
	}
	return strings.Join(parts, " ")
}

func formatRemoteObject(o *cdpruntime.RemoteObject) string {
	switch {
	case o.Type == cdpruntime.RemoteObjectTypeString:
		var s string
		if err := json.Unmarshal(o.Value, &s); err == nil {
			return s
		}
	case o.Description != "":
		return o.Description
	}
	if len(o.Value) > 0 {
		return string(o.Value)
	}
	return string(o.Type)
}

func formatException(d *cdpruntime.ExceptionDetails) string {
	if d.Exception != nil && d.Exception.Description != "" {
		return d.Exception.Description
	}
	return d.Text
}

// checkDialog returns the error of an unexpected dialog that opened during the step that
// returned err. The dialog explains a failure of the step, so it comes first.
func (s *Session) checkDialog(err error) error {
	if dErr := s.watch.takeDialogErr(); dErr != nil {
		if err != nil {
			return fmt.Errorf("%w; then the step failed: %w", dErr, err)
		}
		return dErr
	}
	return err
}

// seenLimit is how many recent responses wait.response can match.
const seenLimit = 500

type seenResponse struct {
	url    string
	status int64
	at     time.Time
}

func (w *pageWatch) addSeen(r seenResponse) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.seen) == seenLimit {
		w.seen = w.seen[1:]
	}
	w.seen = append(w.seen, r)
}

// sawResponse reports whether a response whose URL matches pattern, with status when it is not
// zero, arrived after since.
func (w *pageWatch) sawResponse(pattern string, status int, since time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range w.seen {
		if !r.at.Before(since) && urlMatches(r.url, pattern) && (status == 0 || r.status == int64(status)) {
			return true
		}
	}
	return false
}
