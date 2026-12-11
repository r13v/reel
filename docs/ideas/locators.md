# Locators: Semantic Anchors, Shadow DOM, Iframes, and XPath

## Problem

Real web apps use inputs without `<label>`, dynamic badges inside buttons or list rows, Web Components with Shadow DOM, and embedded `<iframe>` documents.
Current `reel` locators require exact matches on `text` and `name`, ignore Shadow DOM and `<iframe>` boundaries, and lack a `placeholder` anchor.
As a result, authors fall back to brittle CSS selectors that break when data or layout changes.

## Current Behavior

`scene.Locator` in `internal/scene/scene.go` supports `role`, `name`, `testid`, `label`, `text`, `css`, `within`, and `nth`.
`internal/browser/locator.go` has these limits:

- `text` and `name` perform exact matching only.
  A row or button that includes live counters (for example, `hotels.beanstalk_jobs 5 132 35`) fails whenever the numbers change.
  A flash message with a close button (the-internet.herokuapp.com `#flash`: `You logged out of the secure area!` plus `×`) matches no element by its message text.
- Inputs with only a `placeholder` attribute cannot be targeted without `css`.
- `queryByDOM` runs `root.querySelectorAll`, which does not cross open `shadowRoot` boundaries.
- `resolveRoot` always evaluates against the top-level `document` and cannot enter an `<iframe>`.
- Filtering a container by child content requires nested `css` selectors because `hasText` and `has` do not exist.

## Proposal

### 1. Additional Semantic Anchors

Add the following fields to `scene.Locator`:

- `placeholder`: matches `<input>` and `<textarea>` elements by normalized `placeholder` attribute.
- `title`: matches elements by normalized `title` attribute.
- `alt`: matches `<img>` and `<area>` elements by normalized `alt` attribute.

Example:

```yaml
- type: {into: {placeholder: "Filter tubes"}, text: "hotels"}
```

### 2. Substring and Regex Matching

Keep exact matching as the default so existing scenes remain strict and unambiguous.
Add opt-in partial matching for `text`, `name`, `label`, and `placeholder`:

- `exact: false` (substring match, case-insensitive, whitespace-normalized), or
- `/pattern/` syntax (or a dedicated `match: regex` option) for dynamic values such as counters and timestamps.

Example:

```yaml
- click: {role: row, hasText: "hotels.beanstalk_jobs"}
```

### 3. Container Filters and Index Helpers

Add composition filters to narrow ambiguous collections without fragile CSS:

- `hasText`: keeps only candidate elements whose visible text contains the given string (or regex).
- `has`: keeps only candidate elements that contain at least one visible descendant matching a nested `Locator`.
- `first: true` / `last: true`: readable shorthands alongside `nth` (1-based).
  Reject combinations that set more than one of `nth`, `first`, and `last`.

Example:

```yaml
- click:
    within: {css: "tr", hasText: "hotels.beanstalk_jobs"}
    role: button
    name: Kick
```

### 4. Open Shadow DOM Piercing

Update DOM traversal in `internal/browser/locator.go` so `css`, `testid`, `label`, `placeholder`, `title`, `alt`, and `text` traverse open `shadowRoot` trees automatically.
Maintain visibility checks across shadow host ancestors (using `getRootNode().host` when `parentElement` is `null`).

### 5. Iframe Support

Add a `frame` field (`*Locator`) to `scene.Locator` to switch the resolution root to the `contentDocument` of a matching `<iframe>`:

```yaml
- click:
    frame: {css: "iframe[title='Payment']"}
    role: button
    name: Pay
```

Support nested frames by allowing `frame` inside `frame`.
Translate element bounding boxes from the iframe coordinate space to the top-level viewport coordinate space by adding the iframe's viewport offset (recursively for nested frames), so `MoveTo`, click dispatch, `camera`, and `callout` align with the recorded 1080p frame.

### 6. XPath Escape Hatch

Add an `xpath` field to `scene.Locator` evaluated via `document.evaluate(..., XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null)`.
Use it as a low-cost escape hatch alongside `css` when an author needs ancestor (`..`) or sibling (`following-sibling::`) traversal.
Document that `xpath` does not pierce Shadow DOM.

## Non-Goals

- **No React or Vue internal selectors** (`_react=...`, `_vue=...`).
  They rely on private framework internals (`__reactFiber$...`, `__vueParentComponent`), break on minified production builds, vary across framework versions, and are deprecated even in Playwright.
- **No chained DSL syntax** (for example, `a >> b >> c`).
  Keep YAML structured with `within`, `frame`, `has`, and `hasText`.

## Verification

- Test `placeholder`, `title`, and `alt` against standard HTML controls.
- Test `hasText` and `has` on tables with changing numeric badges.
- Test locating and clicking buttons inside an open Shadow DOM component and a nested Shadow DOM component.
- Test locating, clicking, and zooming (`camera.zoom`) on an element inside a scrolled `<iframe>`, verifying click coordinates and highlight rect align with the top-level viewport.
- Test `xpath` with parent and sibling axes, and verify strict single-match errors when multiple nodes match.
