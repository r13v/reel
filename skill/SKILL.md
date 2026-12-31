# reel — Agent Guide for Recording Walkthrough Videos

`reel` records narrated 60fps MP4 walkthrough videos (1920×1080, or the size of an emulated phone or tablet) from a single declarative YAML scene file using installed Google Chrome or Chromium (144+) and an embedded ffmpeg binary.

## Running reel

Run `reel` for the command list and `reel config` for the config flags.

- `reel preview` and `reel record` validate the YAML scene before launching Chrome or calling a TTS provider.
- By default, `reel` uses the persistent Chrome profile at `~/.reel/chrome`, so login cookies carry over from `reel browser` to `reel record`. Only one Chrome process can use that profile at a time. The Chrome password manager is off in that profile: its dialogs do not show in the video but take the next click. With `--attach`, turn off "Warn you if passwords are exposed" in the Chrome settings.
- `--attach` connects to the user's running Chrome instance. Enable `chrome://inspect/#remote-debugging` once in Chrome, and keep the recorded tab active during `reel record --attach`.
- Outputs in `<out>` (default `out/`):
  - `video.mp4` — 1920×1080 (or the device size, see "Device and Touch"), 60fps, H.264 + AAC, BT.709, SAR 1:1, MP4 chapters
  - `video.srt` and `video.vtt` — separate subtitle tracks (not burned in), in short cues of at most two lines (42 characters, fewer for a portrait video) that break at sentence and clause ends
  - `transcript.md` — chaptered transcript with timestamps
  - `review/report.md`, `review/report.json`, `review/sheet.png`, `review/beats/`, `review/actions/`. `reel record` deletes the old ones first, so with `--no-review` there is no report

## Scene YAML Schema

The parser rejects unknown YAML fields (`KnownFields(true)`).

```yaml
title: Saved Views Demo                    # optional title for transcript
url: http://localhost:3000/tasks           # http://, https://, file:///..., or relative file:app.html
voice:
  provider: gemini                         # gemini | elevenlabs | openai | say | espeak
  voice: Kore                              # voice name/ID (optional for say and espeak)
  model: gemini-3.8-flash-tts              # or set via reel config / env var (never hardcoded)
  style: "calm, friendly"                  # optional speaking style / instructions
  # baseUrl: http://127.0.0.1:8880/v1      # optional, openai provider only (e.g. local Kokoro)
theme:                                     # optional #RRGGBB overrides (default: Obsidian + Electric Blue)
  accent: "#3b82f6"                        # highlights, callout border/dot, card accent, diff hunks
  background: "#09090b"                    # card/diff/callout/HUD surface
  text: "#f8fafc"                          # card/diff/callout/HUD foreground text
video:                                     # optional encoding/capture overrides (also in ~/.reel/config.yaml, include, or CLI flags)
  preset: balanced                         # fast (CI, 30fps) | balanced (default, 60fps) | archival (60fps, smallest file)
  size: {width: 1280, height: 720}         # optional output video downscale (keeps page viewport layout intact, like Playwright recordVideo.size)
  fps: 60                                  # 1..60 (overrides preset default; scales capture & cursor stepping)
  crf: 16                                  # 0..51 (optional override)
  review: true                             # false skips out/review/ (CLI: --no-review)
  capture:
    quality: 90                            # JPEG capture quality 1..100
hud: top                                   # key HUD place: top (default, clear of subtitles), top-left, top-right, bottom, bottom-left, bottom-right, or off
include:
  - flows/login.yaml                       # merged before this file's hide, setup, beats
hide:
  - ".dev-toolbar"                         # CSS selectors hidden during capture
# device: iPhone 15                        # optional Playwright device, see "Device and Touch"
clock: {start: "2026-06-01T10:00:00Z"}   # optional page clock, see "Clock and Auth"
auth:                                      # optional, see "Clock and Auth"
  headers: {Authorization: "Bearer ${DEMO_TOKEN}"}
  storageState: .reel-auth.json
mock:                                      # optional fake network answers, see "Network Mocks"
  - {url: /api/tasks, method: GET, json: [{id: 1, title: Ship v2}]}
setup:                                     # executed off-camera before recording starts
  - goto: /tasks
beats:
  - card: {kind: title, title: "Saved Views", subtitle: "Filter and save common task views"}
    chapter: Intro
    duration: 2.5s
  - say: Here is the task list before the change.
    chapter: Before
  - say: Filter to open tasks with one click.
    do:
      - click: {role: button, name: Open only}
      - wait: {text: "3 tasks · Open only"}
    camera:
      zoom: {css: "#count", scale: 1.6}
      highlight: {css: "#count"}
  - say: Then save the view for the team.
    chapter: Save view
    do:
      - click: {role: button, name: Save view}
      - type: {into: {label: View name}, text: Open work}
      - key: Tab
      - key: Tab
      - key: Enter
      - expect: {text: Open work}
    callout:
      text: "Saved filter appears in the toolbar"
      target: {text: Open work}
      position: bottom
```

### `include` Files

Included YAML files may contain only `theme`, `video`, `include`, `hide`, `clock`, `auth`, `mock`, the device fields (`device`, `viewport`, `deviceScaleFactor`, `isMobile`, `hasTouch`, `userAgent`), `setup`, and `beats`. `reel` resolves include paths, `auth.storageState`, and `mock.file` relative to the declaring YAML file. Only one file of a scene can set `clock`, only one file can set `auth`, and only one file can set the device fields. `reel` merges included `theme` and `video` before the current file's entries (parent overrides included), prepends included `hide`, `mock`, `setup`, and `beats` before the current file's entries, and rejects include cycles.

### Theme Customization

Default theme is Obsidian + Electric Blue (`accent: "#3b82f6"`, `background: "#09090b"`, `text: "#f8fafc"`). Precedence: `scene.yaml` > `~/.reel/config.yaml` (`reel config theme`) > default. When recording a project with a distinct brand color in its CSS or Tailwind config, you may set `theme.accent` to match it.

### Clock and Auth

- `clock: {start: <RFC 3339 time>}` sets the page clock before the first load of the scene `url`. The clock replaces `Date`, `setTimeout`, `setInterval`, `clearTimeout`, `clearInterval`, and `performance.now` in each page. It starts at `start` and then runs at normal speed. Use it for dates and times that must be the same in each recording.
- `auth` sets the login state before the first load of the scene `url`:
  - `headers` adds HTTP headers to each request to the origin of the scene `url`, in all tabs. The scene `url` must use `http` or `https`. A value can contain `${VAR}`: `reel` reads `VAR` from the environment, then from `.env` in the current folder or the scene folder. An unset or empty `VAR` fails the scene before Chrome starts. Run only scenes that you trust: a header can send any of these variables to the origin. With `--attach`, another tab of that Chrome also sends the headers to the origin when it loads or reloads a page while `reel` runs.
  - `storageState` is a Playwright storage state file (`cookies` and `origins[].localStorage`). `reel` sets the cookies and the localStorage before the first load. Chrome keeps the cookies in its profile after the run: in `~/.reel/chrome`, or with `--attach`, in the profile of that Chrome. Do not commit the storage state file.

### Network Mocks

`mock` answers requests of the page in place of the server. Use it to record without a backend, to show the same data in each recording, or to show an error or a loading state.

```yaml
url: http://localhost:3000/tasks
mock:                                      # active from the first load, in all tabs
  - {url: /api/tasks, method: GET, json: [{id: 1, title: Ship v2}]}
  - {url: /graphql, bodyContains: GetUser, json: {data: {user: {name: Ann}}}}
beats:
  - do:
      - mock: {url: /api/tasks, method: POST, status: 500, json: {error: boom}, delay: 1s}
      - click: {role: button, name: Save}
      - wait: {response: /api/tasks, status: 500}
  - do:
      - mock: {url: /api/tasks, method: POST, passthrough: true}   # the real server again
      - click: {role: button, name: Retry}
```

- A rule matches by `url` (like `wait.url`: a part of the URL, or its path), and optionally by `method` and by `bodyContains`, a part of the request body.
- The last matching rule wins. A `mock` action adds a rule that stays active until the end of the scene, so it overrides the earlier rules. Put a more exact rule after a general one: `/api/tasks` also matches `/api/tasks/1` and a dev server module such as `/src/api/tasks.ts`.
- Set one answer: `json` (a YAML value; keys are strings or numbers), `body` (text), `file` (such as `fixtures/tasks.json`), `abort: true` (network error), or `passthrough: true` (the real server). `status` alone gives an empty body.
- `status` is 200 by default. `headers` adds or replaces response headers. `Content-Type` comes from the kind of answer or from the file extension. `delay` works with each answer.
- For an API on another origin, `reel` adds the CORS headers and answers the preflight request. `headers` can replace them.
- A page load is never mocked, also not in an iframe. WebSocket messages are not mocked. An answer that a service worker takes from its cache is not mocked; a request that it sends to the network is.
- A `mock` action that no request uses fails the scene. An unused rule of the scene gives a warning in the log and in `out/review/report.md`.
- With `--attach`, the rules also apply to another tab of that Chrome when it loads or reloads a page while `reel` runs.

#### Streaming Answers

`every` streams an SSE answer event by event, such as the reply of an AI chat. It works with `body` and `file`.

```yaml
url: http://localhost:3000
mock:
  - {url: /api/chat, method: POST, file: fixtures/chat.sse, delay: 800ms, every: 60ms}
beats:
  - do:
      - click: {role: button, name: Send}
```

```text
data: {"delta":"Hello"}

data: {"delta":", dear"}

: delay 400ms
data: {"delta":" Ann"}

data: [DONE]
```

- The file is plain SSE, with an empty line between events. To get one from a real API, save the output of `curl -N`.
- `delay` is the time before the answer. `every` is the time between events. A `: delay <duration>` line in an event replaces `every` before that event; `reel` removes the line. Without `every`, the answer arrives all at once, and a `: delay` line is an error.
- `Content-Type` is `text/event-stream` by default. `Set-Cookie` in `headers` does not work with `every`. Chrome runs at most 6 streams at the same time.
- `reel` streams from a server on `127.0.0.1`. Pages from `localhost` can use it at once. For an `https` scene `url`, `reel` gives that origin the Chrome permission to connect to `127.0.0.1` while `reel` runs, also with `--attach`; this needs Chrome 145+. During that time, pages of this origin can send requests to other services on your computer. Chrome blocks the stream on other public pages: a plain `http` site, or an origin that differs from the scene `url`, such as after a redirect or in an iframe.
- `wait: {response: ...}` ends when the stream starts. To wait for the full reply, wait for its last text.

### Device and Touch

The device fields have the names and the meaning of the Playwright context options. Without them, the page is 1920×1080 with a mouse.

- `device: <name>` takes a device from the Playwright device list, such as `iPhone 15`, `iPhone 15 Pro Max`, `Pixel 7`, `Galaxy S9+`, `iPad Pro 11`, `iPad Mini`, `Desktop Chrome`, or a `<name> landscape` variant. The name must match exactly.
- `viewport: {width, height}`, `deviceScaleFactor`, `isMobile`, `hasTouch`, and `userAgent` override the device, or set a device without `device`. `viewport` is the page area in CSS pixels, without the browser bars. `deviceScaleFactor` is from 1 to 5. `isMobile` uses the `<meta name="viewport">` of the page.
- The video is `viewport` × `deviceScaleFactor` pixels, rounded down to even numbers. For example, `iPhone 15` (393×659 at 3) gives a 1178×1976 video. Use `deviceScaleFactor: 2` for a smaller file.
- Cards and diff slides keep their 1920×1080 layout scaled to the short side of the video, so a portrait video gets a narrow card. Callouts and zoom use the CSS pixels of the page.
- With `hasTouch: true`, `click` is a tap, `dblclick` is a double tap, and `drag` is a swipe of one finger (`touchstart`, `touchmove`, `touchend`). Chrome also sends the mouse events and the `click` of a tap. The video shows a dot where the finger is down, and no cursor. `hover`, `move`, `wheel`, and the `button` and `modifiers` of a click fail validation, because a touch screen has no mouse. Use `scroll` to scroll.
- A tab that the page opens loads again when `reel` switches to it, so that it gets the device. This also occurs without a device in a visible Chrome window on a HiDPI screen (`preview`, `--attach`). A tab opened by a form POST sends the POST again.
- With `--attach`, the recording fails when the Chrome window does not fit the screen, such as for a large device or the 1920×1080 desktop on a smaller screen. On Linux, it also fails when `deviceScaleFactor` differs from the pixel ratio of the screen. Record without `--attach`.

### Locators

Every locator must match **exactly one visible element**, unless it sets `nth`, `first`, or `last`. An element is visible when it has a size and no `display: none`, `visibility: hidden`, or `hidden` on it or its parents. `opacity: 0` counts as visible, as for a styled checkbox, so `wait: {hidden: true}` does not end on a fade to `opacity: 0`. `upload.into` can also match a hidden element. When the match count is not 1, the step fails and `reel` prints the candidates. Input actions and `camera`/`callout` targets wait up to 5s for a match.

| Field | Example | Meaning |
|---|---|---|
| `role` + `name` | `{role: button, name: Save}` | Primary locator via CDP `Accessibility.queryAXTree` |
| `testid` | `{testid: save-view}` | `[data-testid="save-view"]` |
| `label` | `{label: View name}` | Form control by `<label>`, `aria-label`, or `aria-labelledby` |
| `placeholder` | `{placeholder: Filter tubes}` | `<input>` or `<textarea>` by its `placeholder` |
| `title` | `{title: Kick all}` | Element by its `title` attribute |
| `alt` | `{alt: Company logo}` | `<img>`, `<area>`, or `<input type="image">` by its `alt` |
| `text` | `{text: "3 tasks · Open only"}` | Exact trimmed visible text (deepest matching element) |
| `css` | `{css: "#count"}` | CSS selector fallback when semantic anchors are unavailable |
| `xpath` | `{xpath: "//span[text()='Beta']/../button"}` | XPath, for parent (`..`) or sibling (`following-sibling::`) steps. Inside `within` or `has`, a path that starts with `/` starts at that element. Cannot be used with `role` |
| `within` | `{within: {css: dialog}, role: button, name: Save}` | Restrict search to a parent locator |
| `hasText` | `{css: tr, hasText: hotels.beanstalk_jobs}` | Keep elements whose text contains the value, case-insensitive |
| `has` | `{css: tr, has: {text: default}}` | Keep elements that contain a visible element that matches the nested locator. The nested locator cannot set `nth`, `first`, or `last` |
| `frame` | `{frame: {css: "iframe#pay"}, role: button, name: Pay}` | Search in the document of a same-origin `<iframe>`. `within` applies inside the frame. Put `frame` in `frame` for a nested frame |
| `nth` | `{css: tr, nth: 2}` | Explicit 1-based index in document order (`nth: 1` is first) |
| `first` / `last` | `{role: button, name: Kick, last: true}` | First or last match. Use only one of `nth`, `first`, and `last`. `wait` and `expect` with `hidden: true` count all matches, so they cannot set these |

Text values (`name`, `label`, `placeholder`, `title`, `alt`, `text`) match exactly after whitespace is normalized. In any text value, including `hasText`, a value written as `/pattern/flags` is a JavaScript regular expression, for live values such as counters: `{text: "/^You logged out/"}`, `{role: button, name: "/^Kick/i"}`. Flags can be `d`, `i`, `m`, `s`, `u`, and `v`. To match plain text that has this form, such as `/api/v`, write it as a regular expression: `"/^\/api\/v$/"`.

Locators search open Shadow DOM trees, except `xpath`. The text of an element does not include text in the shadow trees of its descendants, so locate the element inside the shadow tree. A `css` selector matches inside one tree; it cannot cross a shadow boundary. `frame` cannot enter a cross-origin `<iframe>`, such as a payment widget from another domain, or a `sandbox` iframe without `allow-same-origin`: the step fails with `is cross-origin or sandboxed`.

Prefer `role`+`name`, `testid`, `label`, and `placeholder` over fragile CSS selectors.

### Actions (`setup` and `beats[].do`)

Each action item must set **exactly one** operation:

- **Navigation**:
  - `goto: /path` (relative to `url` or full URL)
  - `back: true`
  - `reload: true`
- **Input**:
  - `click: <Locator>`
  - `click: {<inline Locator>, position: {rx: 0.65, ry: 0.4}, button: right, modifiers: [Shift, Cmd]}`
    - `position` is a point in the element, from its top-left corner: `{x, y}` in screen pixels of the element box (after CSS transforms), or `{rx, ry}` as fractions of its width and height (0 ≤ value < 1). The default is the center. A point outside the viewport needs a `scroll` first. Use `rx`/`ry` on charts and sliders, so the scene still works when the element width changes.
    - `button`: `left` (default), `right`, or `middle`.
    - `modifiers`: `Shift`, `Ctrl`, `Alt` (or `Option`), `Meta` (or `Cmd`). The keystroke HUD shows them during the click. Add `hud: false` next to `click` or `dblclick` to keep the HUD hidden for this click.
  - `dblclick: <Locator>` (takes the same options as `click`)
  - `hover: <Locator>` or `hover: {<inline Locator>, position: {x: 40, y: 12}}`
  - `move: {x: 960, y: 540}` (viewport coordinates; to point at an element, use `hover`)
  - `type: {into: <Locator>, text: "Open work", clear: false, delay: 55ms}`. `clear: true` selects the current content and deletes it with `Backspace`, so React, Vue, and `contenteditable` elements see a real edit. `type` fails on a range, date, time, datetime-local, color, month, or week input: use `fill`.
  - `fill: {into: <Locator>, text: '{"query": "open"}'}` clears the field and inserts all of the text at once. Use it for long text, such as JSON or code. For a range, date, time, datetime-local, color, month, or week input, `fill` sets the value, such as `"70"` or `"2026-12-31"`, and fails if the input does not accept it.
  - `check: <Locator>` and `uncheck: <Locator>` set a checkbox, a radio button, or an element with `role` `checkbox`, `switch`, `radio`, `menuitemcheckbox`, or `menuitemradio`. The locator can also match a `<label>` of the control. `reel` clicks only when the state differs, then waits up to 2s for the new state. The action fails when the state does not change, when the control is disabled and needs a click, and on `uncheck` of a radio button (check another option instead).
  - `key: Enter` (or `Escape`, `Tab`, `Shift+Tab`, `Cmd+K`, `Ctrl+A`, `ArrowDown`, etc. — displays keystroke HUD). Editing shortcuts follow the OS Chrome runs on: `Cmd+A`/`C`/`X`/`V`/`Z` on macOS, `Ctrl+…` on Linux. Add `hud: false` next to `key` to keep the HUD hidden for this key
  - `select: {in: <Locator>, value: open}` or `{in: <Locator>, label: Open}`
  - `drag: {from: <Locator>, to: <Locator>}` or `drag: {from: <Locator>, position: {rx: 0.5, ry: 0.5}, dx: -200, dy: 120}`
    - `reel` presses on `from` (at `position` or the center), moves to the center of `to` or by `dx`/`dy` pixels, and releases. A `to` outside the viewport scrolls into view after the drag starts. The `dx`/`dy` end point must be in the viewport.
    - A `draggable="true"` `from` starts a native HTML5 drag, so one action works for pointer-based and HTML5 lists.
  - `scroll: {target: <Locator>, x: 0, y: 300}` (or window scroll `{y: 400}`)
  - `wheel: {<inline Locator>, position: {rx: 0.5, ry: 0.5}, dy: -360}` turns the mouse wheel over the element, or at the cursor when the action has no locator. Use `wheel` for maps, zoomable charts, and other elements that read wheel events. `scroll` does not send wheel events.
  - `upload: {into: <Locator>, files: [fixtures/sample.png]}` (`into` can be a hidden `<input type="file">`; a `role` locator does not find hidden elements, so use another anchor, such as `testid`, `label`, or `css`)

  Before an input action uses its element, `reel` waits up to 5s until all of these conditions are true:
  - The locator matches exactly one visible element, or `nth`, `first`, or `last` selects one.
  - The element is not disabled and not `aria-disabled="true"` (`click`, `dblclick`, `type`, `fill`, `select`).
  - The element is not read-only and not `aria-readonly="true"` (`fill`).
  - The target point (the center, or `position`) does not move for two animation frames, and no other element covers it (`click`, `dblclick`, `hover`, `type`, `fill`, `check`, `uncheck`, `select`, `drag.from`, and `wheel` with a locator; `drag.to` must only be visible). A pulse around a still point does not stop the action. When a fixed or sticky bar covers the point but not the center of the view, `reel` scrolls the element to the center, unless the element is inside that bar.

  If the time ends, the action fails with the last failed condition, for example `is covered by <div#backdrop>`. For longer loads, use `wait`.
- **Waiting & Assertions**:
  - `wait: {<inline Locator>, url: "/tasks", hidden: false, timeout: 10s}`
  - `wait: {js: "window.chartReady", timeout: 10s}` waits until the JavaScript expression is truthy in the top document. `reel` waits for a promise. An exception does not stop the wait; on timeout the error shows the last exception.
  - `wait: {response: "/api/data", status: 200, timeout: 10s}` waits for a response whose URL matches like `url`. `status` is optional. A response counts when it arrived after the start of the previous action, so put `wait` directly after the action that sends the request.
  - `js` and `response` cannot be combined with a locator, `url`, or each other.
  - `pause: 500ms` (Go duration string: `ms`, `s`, `m`)
  - `expect: {<inline Locator>, url: "/tasks", hidden: false, value: "Open work"}`
  - `expect` does not wait. It fails at once when the condition is false.
- **Clock**: `clock: {advance: 60s}` moves the page clock forward and runs, in time order, each timer that comes due. For example, a chart that adds a point every 10s gets 6 points at once. The scene must set `clock`. The advance applies to the top document of the active tab; an iframe gets the new time when it loads again.
- **Network**: `mock: {url: "/api/tasks", method: POST, status: 500}` changes the answer to the requests that come after it. Put it before the action that sends the request. See "Network Mocks".
- **Tabs**:
  - `tab: {url: "/report"}` waits up to 10s for a tab whose URL matches like `url`, and makes it the active tab. When several tabs match, `reel` uses the first one in the order they opened. Actions, the cursor overlay, and the recording then use that tab. Tabs that the scene opens, such as a `target="_blank"` link or `window.open`, count.
  - `tab: {index: 1}` makes the first tab active again. Index 2 and higher are the new tabs, in the order they opened. When a tab closes, the tabs after it move down by one.
  - A tab keeps its page state between switches. When the scene sets `clock`, `reel` reloads a new tab the first time it becomes active, so that the clock starts before the page scripts.
- **Native Dialogs** (`alert`, `confirm`, `prompt`, `beforeunload`):
  - `dialog: {accept: true}` accepts the next dialog. `dialog: {accept: false}` dismisses it.
  - `dialog: {accept: true, text: "answer"}` types `answer` into a `prompt`.
  - Put `dialog` before the action that opens the dialog, in the same beat or in `setup`.
  - A page with unsaved changes can open a `beforeunload` dialog on `goto`, `back`, or `reload`. To leave the page, put `dialog: {accept: true}` before that action.
  - A dialog without a `dialog` action fails the action, and `reel` dismisses the dialog.
  - A `dialog` action that no dialog uses fails the beat or `setup`.
  - A dialog on the first load of the scene `url` fails the scene, because no action can come before that load. To handle it, put `dialog` in `setup`, and then `goto` the page.
- **Timeline Control & Escape Hatch**:
  - `skip: [<Action>, ...]` (allowed inside `beats[].do` only; pauses frame capture during long waits)
  - `js: "window.scrollTo(0, 0)"`

### Beat Visuals (`camera`, `callout`, `card`, `diff`)

- `camera` (browser beats only; render-time effects):
  - `zoom: {<inline Locator>, scale: 1.6}` (smooth ease-in/hold/ease-out zoom; `scale > 1.0`)
  - `highlight: <Locator>` (focus outline around element using `theme.accent`)
  - `dim: <Locator>` (dims page around element)
- The `camera` and `callout` targets of one beat must fit on one screen. `reel` scrolls to show all of them, and the beat fails when it cannot. Put distant targets in separate beats. Each target must show at least a third of what fits on the screen or in its scroll container.
- `callout` (browser beats only):
  - `{text: "...", target: <Locator>, position: top|bottom|left|right|top-left|top-right|bottom-left|bottom-right}`
- `camera` and `callout` appear after the last action of the beat. They stay until a viewer can read the callout (3.5 words per second, at least 0.6s) and the zoom can move in and out (1.4s). When the narration and `duration` end sooner, `reel` makes the beat longer and the next beat starts later, so keep the callout text short.
- `card` (standalone full-frame slide; cannot combine with `do`/`camera`/`callout`/`diff`):
  - `{kind: title|section|end, title: "...", subtitle: "..."}`
- `diff` (standalone git diff slide; cannot combine with `do`/`camera`/`callout`/`card`):
  - `{path: "internal/app.go", base: "HEAD~1", head: "HEAD", title: "Optional heading"}`
  - A path without differences fails the scene before Chrome starts. A diff that is longer than the slide ends with `… N more lines`; to show a specific part, use a narrower commit range.
- Silent beats (no `say` and no `do`) must set `duration` (e.g., `duration: 2s`).

## TTS Providers & Environment

`reel` resolves TTS credentials and defaults with strict precedence:
1. Process environment variables
2. Local `.env` (working directory or scene directory; never commit `.env`)
3. User config `~/.reel/config.yaml` (`0600`, override path with `REEL_CONFIG_PATH`), managed via `reel config set|unset|path`

`reel` does not hardcode TTS model IDs. Never ask users to paste API keys into chat — ask them to run `reel config set <provider>` in their own terminal and verify with `reel status`.

| Provider | API Key Env | Model Source (`voice.model` or env/config) | Notes |
|---|---|---|---|
| `say` | none | none | macOS built-in voice, free local dry runs |
| `espeak` | none | none | Linux/local offline voice via `espeak-ng` in `PATH` |
| `gemini` | `GEMINI_API_KEY` | `GEMINI_TTS_MODEL` | Requires `voice.voice` (e.g. `Kore`); supports `style` |
| `elevenlabs` | `ELEVENLABS_API_KEY` | `ELEVENLABS_MODEL` | Requires `voice.voice` (voice ID) |
| `openai` | `OPENAI_API_KEY` | `OPENAI_TTS_MODEL` | Set `voice.baseUrl` or `OPENAI_BASE_URL` (`base_url` in config) for local servers (e.g. Kokoro); API key optional with custom `baseUrl` |

`reel` caches synthesized audio and rendered beat clips by content hash under `~/Library/Caches/reel/` (macOS) or `~/.cache/reel/` (Linux). Re-running `reel record` rebuilds only changed beats.

For the voice names of each provider, read `reel skill references/voices.md`.

## Pacing, Camera & Review Rules

1. **Voice sets the pace**: Each beat's narration starts at the exact beginning of the beat. Write short, spoken sentences (8–18 words, ~2–5s each).
2. **Avoid >4s static freezes**: Never leave the screen completely still for more than 4 seconds. Pair longer explanations with a cursor hover, zoom, highlight, or split into two beats.
3. **Use `setup` and `skip`**: Keep login, navigation boilerplate, and slow API loads off-camera.
4. **Verify state with `wait` and `expect`**: After an asynchronous UI update, add `wait` before `expect` or before beat-end `camera`/`callout` measurement so the bounding box and captured frames reflect the updated UI.
5. **Zoom sparingly**: Use `scale: 1.5–1.8` on small targets (counters, badges, dialog actions); avoid zooming on every consecutive beat.
6. **Start from the frame that proves the point**: Before you write the beats, decide which frame shows the result and which frame comes directly before it. The viewer must see the state before the action, the action, and the result, in this order. Do not show the result earlier, such as in a filter that is already on in the first beat or in narration that gives the outcome before the click.
7. **Add `chapter` markers** at major transitions (`Intro`, `Before`, `Save view`, etc.) so viewers can jump in QuickTime/VLC.
8. **Always inspect `out/review/`**:
   - Check `out/review/report.md`: loudness near `-16 LUFS`, zero static segments `> 4s`, small beat drift.
   - Visually inspect `out/review/sheet.png` and `out/review/beats/` to confirm cursor, click ring, typing, key HUD, callouts, and framing look right.
   - Look at the sheet without the narration text. If the images alone do not show what caused each result, add a `highlight` or a `callout`, or split the beat.
   - Inspect the strips in `out/review/actions/`, such as `beat_02_01_click.png`. Each strip shows one input or navigation action of `do` (not `wait`, `expect`, `js`, or the actions in `skip`): before the input, at the input, and 0.3s after the action or at the end of the beat, whichever is first. The last number counts the strips of the beat. Look for an input on the wrong element, an error that shows for a short time, and a result that is visible before its action. The "Actions" table of `report.md` gives the time and the target of each strip.

9. **When a step fails, read `<out>/fail/report.md`**: `reel preview` and `reel record` write `screenshot.png` and `report.md` to `<out>/fail/` (`out/fail/` by default). The report gives the error, the page URL, and the recent console errors, uncaught exceptions, and failed HTTP responses. Each run deletes the old report first.

## Working With the User

Before you write a scene for the user, read `reel skill references/working-with-user.md`. It says which questions to ask, where to stop for the reply, and what to do in a run without a user, such as CI.
