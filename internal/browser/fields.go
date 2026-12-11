package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/chromedp/cdproto/input"
	cdpruntime "github.com/chromedp/cdproto/runtime"

	"github.com/r13v/reel/internal/scene"
)

// jsSelectContent focuses the element and selects all of its content.
const jsSelectContent = `function() {
	this.focus();
	if (this.isContentEditable) {
		const doc = this.ownerDocument, range = doc.createRange();
		range.selectNodeContents(this);
		doc.getSelection().removeAllRanges();
		doc.getSelection().addRange(range);
		return;
	}
	if (typeof this.select !== 'function') {
		throw new Error('is not an input, a textarea, or a contenteditable element');
	}
	this.select();
}`

// clearField selects the content of the field and deletes it with a Backspace key press, so
// the page sees native input events. Frameworks that control the value, such as React and
// Vue, ignore a value that a script sets.
func (s *Session) clearField(ctx context.Context, loc scene.Locator) error {
	el, err := s.Resolve(ctx, loc)
	if err != nil {
		return err
	}
	defer s.Release(el)
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            el.ObjectID,
		FunctionDeclaration: jsSelectContent,
	})
	if err == nil && res.ExceptionDetails != nil {
		err = fmt.Errorf("%s", exceptionText(res.ExceptionDetails))
	}
	if err != nil {
		return fmt.Errorf("clear %s: %w", formatLocator(loc), err)
	}
	for _, typ := range []input.DispatchKeyEventType{input.DispatchKeyEventTypeRawKeyDown, input.DispatchKeyEventTypeKeyUp} {
		if _, err := call(callCtx, input.DispatchKeyEvent, input.DispatchKeyEventParams{
			Type: typ, Key: "Backspace", Code: "Backspace", WindowsVirtualKeyCode: 8,
		}); err != nil {
			return fmt.Errorf("clear %s: %w", formatLocator(loc), err)
		}
	}
	return nil
}

func (s *Session) runFill(ctx context.Context, f scene.FillAction) error {
	if err := s.click(ctx, scene.PointerAction{Locator: f.Into}, 1); err != nil {
		return err
	}
	if err := s.clearField(ctx, f.Into); err != nil {
		return err
	}
	if f.Text != "" {
		callCtx, cancel := s.bindContext(ctx)
		defer cancel()
		if _, err := call(callCtx, input.InsertText, input.InsertTextParams{Text: f.Text}); err != nil {
			return fmt.Errorf("insert text: %w", err)
		}
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

// jsCheckedState returns {checked, radio, disabled} of a checkbox, a radio button, or a
// switch, or of the control of a label.
const jsCheckedState = `function() {
	const el = this.localName === 'label' && this.control ? this.control : this;
	const disabled = el.matches(':disabled') || el.getAttribute('aria-disabled') === 'true';
	if (el.localName === 'input' && (el.type === 'checkbox' || el.type === 'radio')) {
		return { checked: el.checked, radio: el.type === 'radio', disabled };
	}
	const role = el.getAttribute('role');
	if (['checkbox', 'switch', 'radio', 'menuitemcheckbox', 'menuitemradio'].includes(role)) {
		return { checked: el.getAttribute('aria-checked') === 'true', radio: role.endsWith('radio'), disabled };
	}
	return { err: 'is not a checkbox, a radio button, or a switch' };
}`

// runCheck clicks loc only when its checked state differs from want, then waits for the state
// to change.
func (s *Session) runCheck(ctx context.Context, loc scene.Locator, want bool) error {
	verb := map[bool]string{true: "check", false: "uncheck"}[want]
	st, err := s.toggleState(ctx, loc)
	if err != nil {
		return fmt.Errorf("%s: %w", verb, err)
	}
	if st.Radio && !want {
		return fmt.Errorf("uncheck: %s is a radio button; check another option instead", formatLocator(loc))
	}
	if st.Checked == want {
		return nil
	}
	if st.Disabled {
		return fmt.Errorf("%s: %s is disabled", verb, formatLocator(loc))
	}
	if err := s.click(ctx, scene.PointerAction{Locator: loc}, 1); err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		st, err := s.toggleState(ctx, loc)
		if err != nil {
			return fmt.Errorf("%s: %w", verb, err)
		}
		if st.Checked == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: %s did not change its state after the click", verb, formatLocator(loc))
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

// toggleState is the state of a checkbox, a radio button, or a switch.
type toggleState struct {
	Checked  bool   `json:"checked"`
	Radio    bool   `json:"radio"`
	Disabled bool   `json:"disabled"`
	Err      string `json:"err"`
}

func (s *Session) toggleState(ctx context.Context, loc scene.Locator) (toggleState, error) {
	var st toggleState
	el, err := s.waitActionable(ctx, loc, actionChecks{})
	if err != nil {
		return st, err
	}
	defer s.Release(el)
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	byValue := true
	res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID: el.ObjectID, FunctionDeclaration: jsCheckedState, ReturnByValue: &byValue,
	})
	if err == nil && res.ExceptionDetails != nil {
		err = fmt.Errorf("%s", exceptionText(res.ExceptionDetails))
	}
	if err == nil {
		err = json.Unmarshal(res.Result.Value, &st)
	}
	if err != nil {
		return st, fmt.Errorf("read state of %s: %w", formatLocator(loc), err)
	}
	if st.Err != "" {
		return st, fmt.Errorf("%s %s", formatLocator(loc), st.Err)
	}
	return st, nil
}
