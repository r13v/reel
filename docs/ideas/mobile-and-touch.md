# Mobile Viewport and Touch Emulation

## Problem

`reel` records only at a fixed desktop viewport (`1920x1080`) with mouse pointer events.
Teams that build mobile web apps, responsive layouts, or vertical walkthrough videos (9:16 for messaging apps and short-form video) cannot emulate mobile screens, touch gestures, or mobile user agents.

## Current Behavior

- `ViewportWidth` (`1920`) and `ViewportHeight` (`1080`) are hardcoded constants across `internal/browser/session.go`, `internal/browser/capture.go`, `internal/browser/slide.go`, and `internal/render/`.
- `internal/browser/overlay.js` always renders a desktop arrow cursor (`#__cur`) and mouse click ring (`#__ring`).
- `internal/browser/actions.go` dispatches `Input.dispatchMouseEvent` only.
  Components that listen exclusively to `touchstart` / `touchmove` / `touchend` (such as swipe carousels, bottom sheets, or pull-to-refresh) do not respond.

## Proposal

### 1. Scene Viewport and Device Presets

Add an optional top-level `viewport` (or `device`) block to `scene.Scene`:

```yaml
viewport:
  width: 390
  height: 844
  deviceScaleFactor: 2     # renders at 780x1688 crisp pixels
  mobile: true
  touch: true
```

Support a small set of named presets (for example, `desktop-1080p` default, `iphone-15`, `pixel-8`, `tablet`) that expand to explicit `width`, `height`, `deviceScaleFactor`, `mobile`, `touch`, and `userAgent`.

### 2. CDP Emulation

When `viewport` differs from the default `1920x1080` or enables `mobile`/`touch`:

- Apply `Emulation.setDeviceMetricsOverride` (`width`, `height`, `deviceScaleFactor`, `mobile`).
- Apply `Emulation.setTouchEmulationEnabled` when `touch: true`.
- Apply `Emulation.setUserAgentOverride` when a mobile `userAgent` is set.
- Pass the effective pixel dimensions to `Page.startScreencast` (`MaxWidth`, `MaxHeight`) and to the `ffmpeg` render pipeline (cards, diffs, callouts, zoom crop, output resolution).

### 3. Touch Gestures and Touch Indicator

When `touch: true`:

- Replace the desktop arrow cursor in `overlay.js` with a translucent touch-point circle that appears on contact and animates smoothly during swipes.
- Map `click` to `tap` (`touchStart` -> `touchEnd`), or provide explicit `tap` and `swipe` actions:

```yaml
- swipe: {from: {css: ".carousel"}, dx: -260, dy: 0}
```

- Dispatch `Input.dispatchTouchEvent` (`touchStart`, interpolated `touchMove` steps at 16 ms intervals, `touchEnd`).

### 4. Output Framing Options (Optional Follow-Up)

By default, output MP4 matches the scaled viewport dimensions (even-rounded for H.264 `yuv420p`).
As a later enhancement, allow a `frame: phone` render option that centers a mobile capture inside a 1920x1080 canvas with a themed background for landscape players.

## Scope and Sequencing

This is a **P2** feature.
Implement it after P0 reliability and P1 locator/input work, because lifting the hardcoded `1920x1080` assumption touches `browser`, `slide`, `render`, and `review`.

## Verification

- Record a vertical mobile scene (`390x844`, `deviceScaleFactor: 2`, `touch: true`) against a local `httptest` page with responsive media queries and a touch-only swipe carousel.
- Verify the output MP4 dimensions, aspect ratio, card/diff/callout scaling, and touch-event delivery (`touchstart`, `touchmove`, `touchend`).
- Verify desktop `1920x1080` scenes produce unchanged output when `viewport` is omitted.
