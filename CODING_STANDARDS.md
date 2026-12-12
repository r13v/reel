# Coding Standards

Reviewers check each change against these rules.

## Browser Actions

For each new or changed action in `internal/browser`, define and test the behavior in these cases:

- The element is disabled, `aria-disabled="true"`, or read-only.
- The element is already in the requested state, such as a checked checkbox.
- The element is hidden, covered by another element, or outside the viewport.
- The element is inside a same-origin frame. Rects and points are in top-level viewport coordinates.
- The locator matches no element or several elements.
- The action scrolls the page, and the element is inside a fixed or sticky element, or a full-screen backdrop covers it. The action must not scroll the page when scrolling cannot make the element actionable.

For an action or a wait that works with tabs, network requests, or JavaScript, also define and test these cases:

- The tab closes before or during the action, such as a popup that calls `window.close()`.
- A check of a wait can block, such as a promise that never settles. Each check must end within the timeout of the wait.
- The code builds a URL pattern or compares URLs. Chrome uses canonical URLs: the scheme and the host are in lower case, and a default port is left out.

For each failure, decide whether the action waits for the page to change or fails at once:

- Wait (`notReadyError`) only when a later page state can make the action pass.
- Fail at once when the scene itself is wrong, such as `uncheck` on a radio button.

Confirm each bug fix with a test that fails before the fix.

## Tests

`internal/browser/testdata/kitchensink` repeats the mechanics of real web apps. When a change adds or changes an action, add a case for it to the fixture and to `kitchensink_test.go`.

Add a test case only when it reaches a code branch or a result that no other test reaches. Before you add a case, search the pages in `internal/browser/*_test.go` and the kitchen-sink fixture for the same mechanic.

When a test checks the rect of an element or checks that another element covers it, the test first checks on the page that the element is in the state that the test expects. For example, it checks that the element is visible in each frame around it, or that the other element is on top of it.
