# Kitchen-Sink Test Harness and Agent Benchmark

## Problem

Unit tests and minimal HTML fixtures do not catch the failure modes that appear on real web applications: auto-refreshing dashboards, controlled inputs, portaled dropdowns, canvas charts, maps, iframes, Shadow DOM, and native dialogs.
Without a comprehensive, deterministic test suite, regressions in browser control or screencast capture surface only when users record real apps.

## Current Behavior

`internal/browser/browser_test.go` tests basic Chrome launch, profile locks, and small inline HTML pages.
There is no shared fixture application that exercises complex UI widgets, flaky timing conditions, or end-to-end recording under stress.

## Proposal

### 1. Local Kitchen-Sink Fixture App

Create a self-contained HTML/JS/CSS test fixture served via `httptest.NewServer` (no external network requests, no external npm dependencies, deterministic behavior).
Organize the fixture into routes or tabs so individual Go integration tests stay fast and isolated:

| Route / Area | Controls and Edge Cases |
|---|---|
| `/forms` | React-style controlled input (overrides `value` setter), `contenteditable` editor, `<input type="range">`, `<input type="date">`, `<input type="file">`, checkbox + `role="switch"`, portaled custom combobox/dropdown rendered in `document.body`, delayed autocomplete, multi-select tags, TodoMVC-style checkbox with `opacity: 0` on top of a painted label, row action button that shows only on `:hover`, flash message with a close button `×` next to its text |
| `/flaky` | 500 ms `auto-refresh` DOM rerender with changing counters, 300 ms delayed button mount, CSS-animated modal (moving bounding box), sticky header and temporary toast covering a target button, virtualized list that renders rows only on scroll, modal that opens 1 s after load and covers the page until it is closed |
| `/charts` | SVG bar chart with hover tooltips, `<canvas>` chart with click hit-testing and drag-to-zoom brush selection, live `setInterval(..., 10000)` throughput chart (tests `clock`) |
| `/map` | Interactive `<canvas>` tile/marker map supporting pan via `drag` (`dx`/`dy`), zoom via `wheel`, and marker click via `position` offsets |
| `/dnd` | Pointer-based sortable kanban columns, HTML5 `draggable="true"` list reordering, draggable split-pane divider |
| `/browser` | Native `alert()`, `confirm()`, and `prompt()`; same-origin and nested `<iframe>` (with scroll offset); Web Component with open Shadow DOM; `target="_blank"` popup link; History API `pushState` SPA navigation |
| `/auth` | Endpoint requiring `Authorization` header and cookie/localStorage token (returns 401 otherwise), plus a delayed `/api/data` endpoint for `wait.response`, login form that submits a password and then changes the route with `pushState` |

The `/forms`, `/flaky`, and `/auth` additions repeat patterns that a manual run on the-internet.herokuapp.com, demo.playwright.dev/todomvc, and saucedemo.com found on 2026-12-11.
The Chrome "Change your password" dialog after a login with a leaked password needs a configured Chrome profile and a network call to Google, so the fixture cannot show it; `TestChromeKeepsPasswordManagerOff` checks that Chrome loads the preferences that turn it off.

### 2. Automated Integration Test Matrix

Run Go integration tests (gated by a build tag or `go test ./internal/browser/...` with Chrome detection) that execute `Session.RecordScene` against each route and assert:

- Every action reaches the expected DOM/JS state (verified by `expect` and page-side event logs).
- Screencast capture completes without hanging and produces valid JPEG frames for every beat (no 0-frame beats, no deadlock on dialogs).
- `camera.zoom`, `camera.highlight`, and `callout` rectangles match the visual element position, including inside scrolled iframes.
- Intentional failures (missing locator, unexpected `confirm`, JS exception, HTTP 500) fail within the configured timeout and produce `<out>/fail/report.md`, `report.json`, and `screenshot.png`.

### 3. Agent Benchmark (Manual / Periodic Eval)

Use the same kitchen-sink app as a benchmark for coding agents (Claude Code, Codex, etc.):

1. Start the fixture server locally (for example, via a small `go run ./cmd/testapp` helper or test binary).
2. Give the agent a fixed prompt: record a 20-second narrated walkthrough covering 4–5 tricky interactions (for example, auto-refresh table + canvas chart + confirm dialog + iframe).
3. Track two metrics before and after `reel` improvements:
   - number of `reel preview` / `reel record` retries before a passing video;
   - whether the agent solved failures on the first retry using `<out>/fail/` diagnostics.

## Non-Goals

- Do not test against live third-party websites in CI; external sites change markup, rate-limit, and cause unrelated flakiness.
- Do not bundle heavy frontend frameworks (React, Mapbox, ECharts) into the repository; emulate their exact browser mechanics (value setter trap, portals, canvas hit-testing, wheel/pointer listeners) in vanilla JS.

## Verification

- `go test ./internal/browser/...` runs the full kitchen-sink matrix locally and in CI under headless Chrome without internet access.
- Every new feature from `docs/ideas/` adds its test case to the kitchen-sink fixture before merging.
