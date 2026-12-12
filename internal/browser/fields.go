package browser

import (
	"context"
	"encoding/json"
	"errors"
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

// jsPicker defines picker(el): el, or the control of label el, when it is an input that has a
// picker in place of text, such as a range or a date; else null. A user cannot type into these
// inputs, and a click on a range moves its thumb.
const jsPicker = `const picker = (el) => {
	const c = el.localName === 'label' && el.control ? el.control : el;
	return c.localName === 'input' && ['color', 'date', 'datetime-local', 'month', 'range', 'time', 'week'].includes(c.type) ? c : null;
};
`

// jsSetPickerValue sets the value of a picker input and sends input and change events. The
// setter of the prototype passes the value trackers that React and Vue put on the element.
// It returns {text: true} for other elements, {err} when the input cannot take the value,
// and {} when it took the value or already had it.
const jsSetPickerValue = `function(text) {` + jsPicker + `
	const input = picker(this);
	if (!input) return { text: true };
	const v = text.trim(), prop = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value');
	// The browser keeps a value in a normal form, such as "#ff0000" for "#FF0000". An input
	// with no limits gives that form, or "" when it cannot read the text.
	let normal;
	if (input.type === 'range') {
		normal = v !== '' && isFinite(v) ? String(Number(v)) : '';
	} else {
		const probe = input.ownerDocument.createElement('input');
		probe.type = input.type;
		prop.set.call(probe, v);
		normal = input.type === 'color' && !/^#[0-9a-f]{6}$/i.test(v) ? '' : prop.get.call(probe);
	}
	if (normal === '') return { err: 'cannot read "' + v + '" as a ' + input.type + ' value' };
	const old = prop.get.call(input);
	if (old === normal) return {};
	prop.set.call(input, normal);
	if (prop.get.call(input) !== normal) {
		prop.set.call(input, old);
		const defaults = input.type === 'range' ? { min: '0', max: '100', step: '1' } : {};
		const limits = ['min', 'max', 'step'].map((a) => [a, input.getAttribute(a) || defaults[a]]).filter(([, x]) => x);
		return { err: 'does not accept "' + v + '"' + (limits.length ? ' (' + limits.map(([a, x]) => a + ' ' + x).join(', ') + ')' : '') };
	}
	input.focus();
	input.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
	input.dispatchEvent(new Event('change', { bubbles: true }));
	return {};
}`

func (s *Session) runFill(ctx context.Context, f scene.FillAction) error {
	el, err := s.pointAt(ctx, f.Into, actionChecks{enabled: true, editable: true, pointer: true})
	if err != nil {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	byValue := true
	res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            el.ObjectID,
		FunctionDeclaration: jsSetPickerValue,
		Arguments:           []*cdpruntime.CallArgument{{Value: mustJSON(f.Text)}},
		ReturnByValue:       &byValue,
	})
	s.Release(el)
	if err == nil && res.ExceptionDetails != nil {
		err = fmt.Errorf("%s", exceptionText(res.ExceptionDetails))
	}
	var out struct {
		Text bool   `json:"text"`
		Err  string `json:"err"`
	}
	if err == nil {
		err = json.Unmarshal(res.Result.Value, &out)
	}
	if err == nil && out.Err != "" {
		err = errors.New(out.Err)
	}
	if err != nil {
		return fmt.Errorf("fill %s: %w", formatLocator(f.Into), err)
	}
	if !out.Text {
		return sleepCtx(ctx, 180*time.Millisecond)
	}
	if err := s.click(ctx, scene.PointerAction{Locator: f.Into}, 1, false); err != nil {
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
	if err := s.click(ctx, scene.PointerAction{Locator: loc}, 1, false); err != nil {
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
