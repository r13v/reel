# Inputs, Canvas Interactions, Drag, and Wheel

## Problem

Modern web apps contain interactive surfaces that do not map to simple center-of-element clicks or `element.scrollBy`:

- Canvas charts, maps, and drawing tools require clicks, hovers, and drags at specific offsets inside one `<canvas>` element.
- Maps, zoomable charts, and virtualized lists respond to mouse wheel events, not `scrollBy`.
- Sliders, split-pane resizers, and map panning require dragging by a pixel delta `(dx, dy)` rather than from one DOM element to another.
- Checkboxes and switches need idempotent `check`/`uncheck` actions so scenes do not toggle them into the wrong state.
- Controlled inputs in React/Vue ignore direct `el.value = ""` assignments.

## Current Behavior

In `internal/browser/actions.go`:

- `click`, `dblclick`, and `hover` always target the exact center of the element with the left mouse button and no keyboard modifiers.
- `drag` requires both `from` and `to` locators and dispatches pointer events only (no HTML5 Drag-and-Drop events and no relative `dx`/`dy` drag).
- `drag` scrolls `to` into view first and then `from`. When the two elements do not fit in one viewport, the second scroll can move `to` out of view, and the cursor drops outside the viewport.
- `scroll` animates `scrollTo` in JS and never dispatches `Input.dispatchMouseEvent` with type `mouseWheel`.
- `type` with `clear: true` sets `this.value = ""` and dispatches a synthetic `input` event, which fails on React controlled inputs and `contenteditable` elements.
- No `check`, `uncheck`, or fast `fill` action exists.

## Proposal

### 1. Click and Hover Options

Extend `click`, `dblclick`, and `hover` to accept optional parameters while remaining backwards-compatible with the existing locator-only form:

- `position`: `{x, y}` offset from the element's top-left corner in CSS pixels, or normalized ratios (for example, `{rx: 0.75, ry: 0.5}`) so scenes survive minor width changes on charts and sliders.
- `button`: `left` (default), `right`, or `middle`.
- `modifiers`: list of `Shift`, `Control`, `Alt`, `Meta` (or `Cmd`).

Example:

```yaml
- click:
    target: {css: "canvas.chart"}
    position: {rx: 0.65, ry: 0.4}
    button: right
```

### 2. Mouse Wheel Action

Add a `wheel` action that moves the cursor to an optional `target` (with optional `position`) and dispatches smooth `Input.dispatchMouseEvent` calls of type `mouseWheel` with `deltaX` and `deltaY`:

```yaml
- wheel: {target: {css: ".map-canvas"}, dy: -360}
```

Split large wheel deltas into multiple frames (~16 ms apart) so map and chart zoom animations look smooth in the 60 fps recording.

### 3. Relative Drag and HTML5 Drag-and-Drop

Extend `drag` to support:

- **Relative offset**: `{from: <Locator>, dx: 240, dy: -80}` (with optional `position` inside `from`) for map panning, chart brush selection, range sliders, and split-pane resizing.
- **HTML5 DnD**: when `from` has `draggable="true"`, dispatch compatible drag events (`dragstart`, `dragenter`, `dragover`, `drop`, `dragend`) in addition to smooth cursor movement, or let Chrome initiate native drag over CDP (`Input.dispatchDragEvent` where needed).

Example:

```yaml
- drag:
    from: {css: ".map-canvas"}
    position: {rx: 0.5, ry: 0.5}
    dx: -200
    dy: 120
```

### 4. Idempotent Check and Uncheck

Add `check: <Locator>` and `uncheck: <Locator>` actions for `<input type="checkbox">`, `<input type="radio">`, and elements with `role="checkbox"` or `role="switch"`.

- Inspect the current state (`el.checked` or `aria-checked === "true"`).
- If the element is already in the requested state, do not click it.
- Otherwise, move the cursor and click the element, then verify the state changed.

### 5. Reliable Clear, Fill, and Contenteditable

- Fix `type` with `clear: true`: focus the element, select all content (`Cmd+A` on macOS / `Ctrl+A` on Linux, or `select()` / `Range` selection for `contenteditable`), and press `Backspace` before typing.
  This triggers native browser input pipelines and works with React, Vue, Svelte, and `contenteditable`.
- Add `fill: {into: <Locator>, text: "..."}` for instant replacement of long text (such as JSON queries or code snippets) without per-character typing delay.

## Non-Goals

- Do not expose low-level `mouseDown`/`mouseUp` primitives in YAML; keep higher-level `click`, `hover`, `drag`, and `wheel` actions so cursor state stays consistent.

## Verification

- Test `position` clicks on a `<canvas>` that records the exact clicked `(x, y)` coordinates.
- Test `wheel` on a canvas zoom widget that listens only to `wheel` events.
- Test `drag` with `{dx, dy}` on a range slider, a split-pane divider, and a pan-able canvas, plus HTML5 `draggable="true"` reordering.
- Test `check` and `uncheck` twice in a row on both `<input type="checkbox">` and `role="switch"` to confirm idempotency.
- Test `type` with `clear: true` and `fill` on a React-style controlled input (overriding the value setter) and on a `contenteditable` div.
