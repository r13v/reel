# Coding Standards

Reviewers check each change against these rules.

## Browser Actions

For each new or changed action in `internal/browser`, define and test the behavior in these cases:

- The element is disabled or `aria-disabled="true"`.
- The element is already in the requested state, such as a checked checkbox.
- The element is hidden, covered by another element, or outside the viewport.
- The element is inside a same-origin frame. Rects and points are in top-level viewport coordinates.
- The locator matches no element or several elements.

For an action or a wait that works with tabs, network requests, or JavaScript, also define and test these cases:

- The tab closes before or during the action, such as a popup that calls `window.close()`.
- A check of a wait can block, such as a promise that never settles. Each check must end within the timeout of the wait.
- The code builds a URL pattern or compares URLs. Chrome uses canonical URLs: the scheme and the host are in lower case, and a default port is left out.

For each failure, decide whether the action waits for the page to change or fails at once:

- Wait (`notReadyError`) only when a later page state can make the action pass.
- Fail at once when the scene itself is wrong, such as `uncheck` on a radio button.

Confirm each bug fix with a test that fails before the fix.
