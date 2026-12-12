# reel — Agent Guide for Recording Walkthrough Videos

`reel` records narrated 60fps MP4 walkthrough videos (1920×1080, or the size of an emulated phone or tablet) from a single declarative YAML scene file using installed Google Chrome or Chromium (144+) and an embedded ffmpeg binary.

## Running reel

Run `reel` for the command list and `reel config` for the config flags.

- `reel preview` and `reel record` validate the YAML scene before launching Chrome or calling a TTS provider.
- By default, `reel` uses the persistent Chrome profile at `~/.reel/chrome` so login cookies carry over from `reel browser` to `reel record`. Only one Chrome process may use that profile at a time. `reel` turns off the Chrome password manager in that profile, because its dialogs, such as "Change your password" after a login with a leaked test password, do not show in the video but take the next click. With `--attach`, turn off "Warn you if passwords are exposed" in the Chrome settings yourself.
- `--attach` connects to the user's running Chrome instance. Enable `chrome://inspect/#remote-debugging` once in Chrome, and keep the recorded tab active during `reel record --attach`.
- Outputs in `<out>` (default `out/`):
  - `video.mp4` — 1920×1080 (or the device size, see "Device and Touch"), 60fps, H.264 + AAC, BT.709, SAR 1:1, MP4 chapters
  - `video.srt` and `video.vtt` — separate subtitle tracks (not burned in)
  - `transcript.md` — chaptered transcript with timestamps
  - `review/report.md`, `review/report.json`, `review/sheet.png`, `review/beats/`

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
include:
  - flows/login.yaml                       # merged before this file's hide, setup, beats
hide:
  - ".dev-toolbar"                         # CSS selectors hidden during capture
# device: iPhone 15                        # optional Playwright device, see "Device and Touch"
clock: {start: "2026-06-01T10:00:00Z"}   # optional page clock, see "Clock and Auth"
auth:                                      # optional, see "Clock and Auth"
  headers: {Authorization: "Bearer ${DEMO_TOKEN}"}
  storageState: .reel-auth.json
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

Included YAML files may contain only `theme`, `include`, `hide`, `clock`, `auth`, the device fields (`device`, `viewport`, `deviceScaleFactor`, `isMobile`, `hasTouch`, `userAgent`), `setup`, and `beats`. `reel` resolves include paths and `auth.storageState` relative to the declaring YAML file. Only one file of a scene can set `clock`, only one file can set `auth`, and only one file can set the device fields. `reel` merges included `theme` before the current file's `theme` (parent overrides included), prepends included `hide`, `setup`, and `beats` before the current file's entries, and rejects include cycles.

### Theme Customization

Default theme is Obsidian + Electric Blue (`accent: "#3b82f6"`, `background: "#09090b"`, `text: "#f8fafc"`). Precedence: `scene.yaml` > `~/.reel/config.yaml` (`reel config theme`) > default. When recording a project with a distinct brand color in its CSS or Tailwind config, you may set `theme.accent` to match it.

### Clock and Auth

- `clock: {start: <RFC 3339 time>}` sets the page clock before the first load of the scene `url`. The clock replaces `Date`, `setTimeout`, `setInterval`, `clearTimeout`, `clearInterval`, and `performance.now` in each page. It starts at `start` and then runs at normal speed. Use it for dates and times that must be the same in each recording.
- `auth` sets the login state before the first load of the scene `url`:
  - `headers` adds HTTP headers to each request to the origin of the scene `url`, in all tabs. Requests to other origins do not get them. The scene `url` must use `http` or `https`. A value can contain `${VAR}`. `reel` reads `VAR` from the environment, then from `.env` in the current folder or the scene folder. If `VAR` is not set or is empty, the scene fails before Chrome starts. A header can send any of these variables to the origin, so run only scenes that you trust. `reel` does not print the header values. With `--attach`, the other tabs of that Chrome also get the headers on requests to the origin while `reel` runs.
  - `storageState` is a Playwright storage state file (`cookies` and `origins[].localStorage`). `reel` sets the cookies and the localStorage before the first load. Chrome keeps the cookies in its profile after the run: in `~/.reel/chrome`, or with `--attach`, in the profile of that Chrome. Do not commit the storage state file.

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

Every locator must match **exactly one visible element**, unless it sets `nth`, `first`, or `last`. An element is visible when it has a size and no `display: none`, `visibility: hidden`, or `hidden` on it or its parents. An element with `opacity: 0` is visible, because pages often put a transparent control, such as a styled checkbox, on top of its picture. So `wait: {hidden: true}` does not end when an element only fades to `opacity: 0`. Exception: `upload.into` matches an element that is in the page but can be hidden, because file inputs are often hidden behind a styled drop zone. If a locator matches 0 or more than 1 visible element, the step fails and `reel` prints the candidates. Input actions and `camera`/`callout` targets first wait up to 5s for a match. `expect` fails at once.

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
    - `position` is a point inside the element, measured from its top-left corner. Use `{x, y}` in pixels of the element box as drawn on screen (after CSS transforms), or `{rx, ry}` as fractions of its width and height (from 0 up to, but not including, 1). Without `position`, the cursor goes to the center. When the point is outside the viewport, scroll the page first (for example with `scroll`). Use `rx`/`ry` on charts and sliders, so that the scene still works when the element width changes.
    - `button`: `left` (default), `right`, or `middle`.
    - `modifiers`: `Shift`, `Ctrl`, `Alt` (or `Option`), `Meta` (or `Cmd`). The keystroke HUD shows them during the click.
  - `dblclick: <Locator>` (takes the same options as `click`)
  - `hover: <Locator>` or `hover: {<inline Locator>, position: {x: 40, y: 12}}`
  - `move: {x: 960, y: 540}` (viewport coordinates; to point at an element, use `hover`)
  - `type: {into: <Locator>, text: "Open work", clear: false, delay: 55ms}`. `clear: true` selects the current content and deletes it with `Backspace`, so React, Vue, and `contenteditable` elements see a real edit. `type` fails on a range, date, time, datetime-local, color, month, or week input: use `fill`.
  - `fill: {into: <Locator>, text: '{"query": "open"}'}` clears the field and inserts all of the text at once. Use it for long text, such as JSON or code. For a range, date, time, datetime-local, color, month, or week input, `fill` sets the value, such as `"70"` or `"2026-12-31"`, and fails if the input does not accept it.
  - `check: <Locator>` and `uncheck: <Locator>` set a checkbox, a radio button, or an element with `role` `checkbox`, `switch`, `radio`, `menuitemcheckbox`, or `menuitemradio`. The locator can also match a `<label>` of the control. When the control already has the state, `reel` does not click it. After the click, `reel` waits up to 2s for the new state and fails if the state does not change. `uncheck` fails on a radio button: check another option instead. When a click is necessary and the control is disabled, the action fails.
  - `key: Enter` (or `Escape`, `Tab`, `Shift+Tab`, `Cmd+K`, `Ctrl+A`, `ArrowDown`, etc. — displays keystroke HUD). Editing shortcuts follow the OS Chrome runs on: `Cmd+A`/`C`/`X`/`V`/`Z` on macOS, `Ctrl+…` on Linux
  - `select: {in: <Locator>, value: open}` or `{in: <Locator>, label: Open}`
  - `drag: {from: <Locator>, to: <Locator>}` or `drag: {from: <Locator>, position: {rx: 0.5, ry: 0.5}, dx: -200, dy: 120}`
    - `reel` presses the mouse on `from` (at `position`, or at the center), moves to the center of `to` or by `dx`/`dy` pixels, and releases.
    - When `to` is outside the viewport, `reel` scrolls it into view after the drag starts.
    - The end point of `dx`/`dy` must be in the viewport.
    - Chrome starts a native HTML5 drag and drop when `from` is `draggable="true"`, so the same action works for pointer-based and HTML5 lists.
  - `scroll: {target: <Locator>, x: 0, y: 300}` (or window scroll `{y: 400}`)
  - `wheel: {<inline Locator>, position: {rx: 0.5, ry: 0.5}, dy: -360}` turns the mouse wheel over the element, or at the cursor when the action has no locator. Use `wheel` for maps, zoomable charts, and other elements that read wheel events. `scroll` does not send wheel events.
  - `upload: {into: <Locator>, files: [fixtures/sample.png]}` (`into` can be a hidden `<input type="file">`; a `role` locator does not find hidden elements, so use another anchor, such as `testid`, `label`, or `css`)

  Before an input action uses its element, `reel` waits up to 5s until all of these conditions are true:
  - The locator matches exactly one visible element, or `nth`, `first`, or `last` selects one.
  - The element is not disabled and not `aria-disabled="true"` (`click`, `dblclick`, `type`, `fill`, `select`).
  - The element is not read-only and not `aria-readonly="true"` (`fill`).
  - The target point (the center, or `position`) does not move for two animation frames, and no other element covers that point (`click`, `dblclick`, `hover`, `type`, `fill`, `check`, `uncheck`, `select`, `drag.from`, and `wheel` with a locator). For `drag.to`, the element must only be visible. An animation that keeps the point in place, such as a pulse around the center, does not stop the action. When a fixed or sticky bar, such as a header, covers the point but not the center of the view, `reel` scrolls the element to the center. An element inside such a bar is not scrolled.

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
- `callout` (browser beats only):
  - `{text: "...", target: <Locator>, position: top|bottom|left|right|top-left|top-right|bottom-left|bottom-right}`
- `card` (standalone full-frame slide; cannot combine with `do`/`camera`/`callout`/`diff`):
  - `{kind: title|section|end, title: "...", subtitle: "..."}`
- `diff` (standalone git diff slide; cannot combine with `do`/`camera`/`callout`/`card`):
  - `{path: "internal/app.go", base: "HEAD~1", head: "HEAD", title: "Optional heading"}`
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

### Voices by Provider

- `gemini`: multilingual prebuilt voices (`Kore`, `Puck`, `Charon`, `Fenrir`, `Aoede`, `Zephyr`, `Leda`, `Orus`) speak the language of `say` automatically; models include `gemini-3.8-flash-tts` and `gemini-3.8-flash-lite-tts`.
- `openai`: `alloy`, `ash`, `coral`, `echo`, `fable`, `nova`, `onyx`, `sage`, `shimmer` (or server-specific voices when using a custom `baseUrl` such as Kokoro).
- `elevenlabs`: set `voice` to a voice ID from your account and pair it with a multilingual model (for example `eleven_multilingual_v2`).
- `say`: macOS system voices; list installed voices with `say -v '?'` (omit `voice` to use the system default).
- `espeak`: `espeak-ng` voices (for example `en`, `ru`); list installed voices with `espeak-ng --voices` (omit `voice` to use the default).

## Pacing, Camera & Review Rules

1. **Voice sets the pace**: Each beat's narration starts at the exact beginning of the beat. Write short, spoken sentences (8–18 words, ~2–5s each).
2. **Avoid >4s static freezes**: Never leave the screen completely still for more than 4 seconds. Pair longer explanations with a cursor hover, zoom, highlight, or split into two beats.
3. **Use `setup` and `skip`**: Keep login, navigation boilerplate, and slow API loads off-camera.
4. **Verify state with `wait` and `expect`**: After an asynchronous UI update, add `wait` before `expect` or before beat-end `camera`/`callout` measurement so the bounding box and captured frames reflect the updated UI.
5. **Zoom sparingly**: Use `scale: 1.5–1.8` on small targets (counters, badges, dialog actions); avoid zooming on every consecutive beat.
6. **Add `chapter` markers** at major transitions (`Intro`, `Before`, `Save view`, etc.) so viewers can jump in QuickTime/VLC.
7. **Always inspect `out/review/`**:
   - Check `out/review/report.md`: loudness near `-16 LUFS`, zero static segments `> 4s`, small beat drift.
   - Visually inspect `out/review/sheet.png` and `out/review/beats/` to confirm cursor, click ring, typing, key HUD, callouts, and framing look right.

8. **When a step fails, read `<out>/fail/report.md`**: `reel preview` and `reel record` write `screenshot.png` and `report.md` to `<out>/fail/` (`out/fail/` by default). The report gives the error, the page URL, and the recent console errors, uncaught exceptions, and failed HTTP responses. Each run deletes the old report first.
## Working With the User

Ask only questions whose answer changes the video. Stop at most twice per video: for the plan and for the script. Decide all other points yourself and list them in one line.

### Non-Interactive Runs

A run is non-interactive when one of these is true:

- The `CI` environment variable is set.
- The host cannot get a reply from the user (for example, a headless `claude -p` run).
- The user told you to proceed without questions.

In a non-interactive run:

1. Do not stop for questions. Take each recommended option.
2. Select the voice: `voice.provider` from the scene; if not set, a cloud provider that `reel status` shows as `ready`; if none, `say` or `espeak` when `reel status` shows it as `ready`.
3. List the decisions you took in the final output (for example, the PR comment, the job log, or the chat reply).

### Stop 1: Plan

If the user did not say what the video must show, ask only that and wait for the reply.

Read the PR, feature, or task and run `reel status`. Then send one message with at most two questions:

- **Video angle.** Ask only when the change can be shown in really different ways. Give 2–3 options that differ in what the viewer sees: for example, before → after on one real flow, a tour of each new control, a bug reproduction and then the fix, with or without a `diff` slide. For each option, give one line: what the viewer sees and the approximate length.
- **Voice.** Ask only when `reel status` shows a cloud provider as `ready`:
  - **A: Local only** (`say`/`espeak`). Free, robotic.
  - **B: Local draft, then cloud.** The user reviews the script and pacing with the free voice; the cloud voice is paid for once. Recommend B for a new scene.
  - **C: Cloud only.** One pass. Recommend C for a scene that the user already reviewed.

  If no cloud provider is `ready`, do not ask. Use `say` or `espeak` (whichever is `ready`) and tell the user in one line that `reel config set gemini` gives a better voice.

After the questions, list your defaults in one line. Use this format:

```md
❓ **Q1 — Video angle**: <the decision>

- **A: <option>**: <what the viewer sees, ~length>
- **B: <option>**: <what the viewer sees, ~length>

➡️ **Recommend A**: <the reason for this video>

---

❓ **Q2 — Voice**: ...

I will take: <defaults, e.g. narration in English, chapters Intro/Before/After>. Reply "ok" to accept all recommendations, or name an option.
```

Ask in the chat, not with a host question tool. A question tool shortens the options and hides the reason for the recommendation. A reply of "ok" or "yes" accepts all recommendations and defaults.

### Stop 2: Script Review

1. Write the scene. Check it with `reel preview`.
2. For voice option B, set `voice.provider` to `say` or `espeak` and run `reel record`. For the final record, set the cloud provider and its `voice`.
3. Show the script as a numbered list with one line per beat: the chapter, the `say` text, and the action on screen. Give the path to `scene.yaml` and to the draft `video.mp4`, if it exists.
4. Wait for the reply. The user can accept, send beat numbers with new text, or edit `scene.yaml` directly. "ok" means: record the final version.
5. Read `scene.yaml` again before the final `reel record`. The user can have changed it.
