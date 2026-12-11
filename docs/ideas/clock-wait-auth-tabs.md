# Clock Control, Custom Waits, Auth State, and New Tabs

## Problem

Walkthrough recordings frequently run into four environment issues:

1. **Time-dependent UI**: dashboards, charts, and countdowns update on `setInterval` (for example, collecting one data point every 10 seconds) or display live timestamps that make recordings non-deterministic or painfully slow.
2. **Non-DOM readiness**: maps, WebGL canvases, and async charts finish rendering inside JavaScript state or after a specific API response, with no reliable DOM element to wait on.
3. **Authentication in CI and headless runs**: relying solely on manual login via `reel browser` or `--attach` makes automated and repeatable recordings hard to set up.
4. **New tabs and popups**: clicking a link with `target="_blank"` or `window.open` opens a second Chrome target that `reel` never switches to.

## Current Behavior

- `reel` does not control browser time (`Date`, `setTimeout`, `setInterval`, `performance.now`).
- `wait` in `internal/scene/scene.go` supports only a `Locator`, `url`, `hidden`, and `timeout`.
- Auth relies on cookies persisted in `~/.reel/chrome` or `--attach`.
  `reel` cannot set HTTP headers, cookies, or `localStorage` from scene configuration.
- `Session` in `internal/browser/session.go` binds to one Chrome tab context and ignores newly created targets.

## Proposal

### 1. Virtual Clock

Inject a lightweight clock controller via `Page.addScriptToEvaluateOnNewDocument` (enabled only when a scene uses `clock` so normal pages remain untouched):

- **Fixed start time** (scene-level or `setup`): freeze or seed `Date.now()` and `new Date()` to a deterministic timestamp.
- **Fast-forward** (`clock` action inside `setup` or `beats[].do`): advance timers (`setTimeout`, `setInterval`, `Date.now`) by a duration while firing scheduled callbacks in order.

Example:

```yaml
setup:
  - clock: {install: "2026-06-01T10:00:00Z"}
  - goto: /dashboard
  - clock: {fastForward: 60s}   # populates 6 points on a 10s interval chart off-camera
```

Also allow `clock: {pause: true}` and `clock: {resume: true}` for deterministic timestamps in demos.

### 2. JS Condition and Network Waits

Extend `wait` with two explicit, non-heuristic conditions:

- **`wait: {js: "<expr>", timeout: 10s}`**: polls `Runtime.evaluate` until the expression returns a truthy value (for example, checking that a canvas drew non-empty pixels or that an app's own readiness flag is set).
- **`wait: {response: "<url-substring-or-glob>", status: 200, timeout: 10s}`**: waits for a matching `Network.responseReceived` event triggered by the action.
  For request-triggering flows, record network events in a short window or support `after` semantics so fast responses are not missed.

### 3. Declarative Auth: Headers, Cookies, and Storage State

Allow scenes (and `include` files) to configure browser auth state before navigation without committing secrets into YAML:

- **`headers`**: map of extra HTTP headers applied via `Network.setExtraHTTPHeaders` (supports `${ENV_VAR}` expansion from process env / `.env`).
- **`storageState`**: path to a Playwright-compatible JSON file (`cookies` + `origins[].localStorage`), loaded via `Network.setCookies` and an init script before the first navigation.

Example:

```yaml
auth:
  headers:
    Authorization: "Bearer ${DEMO_API_TOKEN}"
  storageState: .reel-auth.json
```

Never log header values or cookie contents in CLI output or failure reports.

### 4. Popup and New-Tab Handling

Subscribe to `Target.targetCreated` / `Target.attachedToTarget` for tabs opened by the current session.

- Add a `tab` (or `switchTab`) action to switch recording and overlay injection to the newly opened tab (`tab: {index: 2}` or `tab: {url: "/report"}`) and back (`tab: {index: 1}`).
- Install the cursor/HUD overlay script on the new tab and restart `StartScreencast` on the active target cleanly.

## Non-Goals

- Do not add full `page.route` HTTP request interception/mocking.
  `reel` records real applications; mocking belongs in the app's own dev/demo server.
- Do not add arbitrary `page.on(...)` event listeners to YAML.

## Verification

- Test `clock.install` and `clock.fastForward` on a page with a `setInterval(..., 10000)` chart and verify 6 points render in under 1 second.
- Test `wait: {js: "..."}` on a delayed async flag and verify timeout behavior when the expression stays falsy.
- Test `wait: {response: "/api/data"}` against an `httptest` endpoint with a 400 ms delay.
- Test `auth.headers` and `auth.storageState` against an `httptest` server that rejects unauthenticated requests with 401.
- Test clicking a `target="_blank"` link, switching to the new tab, interacting with an element there, and switching back.
