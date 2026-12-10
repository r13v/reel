# reel — Agent Guide for Recording PR Walkthrough Videos

`reel` records narrated 1080p60 MP4 walkthrough videos from a single declarative YAML scene file using installed Google Chrome or Chromium (144+) and an embedded ffmpeg binary.

## CLI Commands

```bash
reel                              # Short help
reel --version                    # Print version
reel status                       # Check Chrome, embedded ffmpeg, profile, config, and TTS
reel config set <provider>        # Interactive terminal setup for ~/.reel/config.yaml (0600)
reel config set <provider> --model <id> [--base-url <url>]
                                  # Update non-secret defaults without changing API key
reel config unset <provider>      # Remove provider from ~/.reel/config.yaml
reel config theme [--accent #RRGGBB] [--background #RRGGBB] [--text #RRGGBB] [--reset]
                                  # Customize default accent/background/text colors
reel config path                  # Print config file path
reel update                       # Update reel to the latest release
reel skill                        # Print this guide
reel browser [url]                # Open persistent ~/.reel/chrome visibly for manual login
reel preview [--attach] <scene>   # Run scene in visible Chrome (no TTS, no recording)
reel record [--attach] [--out <dir>] <scene>
                                  # TTS -> headless capture -> render -> out/review/
```

- `reel preview` and `reel record` validate the YAML scene before launching Chrome or calling a TTS provider.
- By default, `reel` uses the persistent Chrome profile at `~/.reel/chrome` so login cookies carry over from `reel browser` to `reel record`. Only one Chrome process may use that profile at a time.
- `--attach` connects to the user's running Chrome instance. Enable `chrome://inspect/#remote-debugging` once in Chrome, and keep the recorded tab active during `reel record --attach`.
- Outputs in `<out>` (default `out/`):
  - `video.mp4` — 1920×1080, 60fps, H.264 + AAC, BT.709, SAR 1:1, MP4 chapters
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

Included YAML files may contain only `theme`, `include`, `hide`, `setup`, and `beats`. `reel` resolves include paths relative to the declaring YAML file, merges included `theme` before the current file's `theme` (parent overrides included), prepends included `hide`, `setup`, and `beats` before the current file's entries, and rejects include cycles.

### Theme Customization

Default theme is Obsidian + Electric Blue (`accent: "#3b82f6"`, `background: "#09090b"`, `text: "#f8fafc"`). Precedence: `scene.yaml` > `~/.reel/config.yaml` (`reel config theme`) > default. When recording a project with a distinct brand color in its CSS or Tailwind config, you may set `theme.accent` to match it.

### Locators

Every locator must match **exactly one visible element**. If a locator matches 0 or more than 1 visible element, `reel` fails immediately and prints the candidates.

| Field | Example | Meaning |
|---|---|---|
| `role` + `name` | `{role: button, name: Save}` | Primary locator via CDP `Accessibility.queryAXTree` |
| `testid` | `{testid: save-view}` | `[data-testid="save-view"]` |
| `label` | `{label: View name}` | Form control by `<label>`, `aria-label`, or `aria-labelledby` |
| `text` | `{text: "3 tasks · Open only"}` | Exact trimmed visible text (deepest matching element) |
| `css` | `{css: "#count"}` | CSS selector fallback when semantic anchors are unavailable |
| `within` | `{within: {css: dialog}, role: button, name: Save}` | Restrict search to a parent locator |
| `nth` | `{css: tr, nth: 2}` | Explicit 1-based index (`nth: 1` is first) |

Prefer `role`+`name`, `testid`, and `label` over fragile CSS selectors.

### Actions (`setup` and `beats[].do`)

Each action item must set **exactly one** operation:

- **Navigation**:
  - `goto: /path` (relative to `url` or full URL)
  - `back: true`
  - `reload: true`
- **Input**:
  - `click: <Locator>`
  - `dblclick: <Locator>`
  - `hover: <Locator>`
  - `move: {to: <Locator>}` or `move: {x: 960, y: 540}`
  - `type: {into: <Locator>, text: "Open work", clear: false, delay: 55ms}`
  - `key: Enter` (or `Escape`, `Tab`, `Shift+Tab`, `Cmd+K`, `Ctrl+A`, `ArrowDown`, etc. — displays keystroke HUD). Editing shortcuts follow the OS Chrome runs on: `Cmd+A`/`C`/`X`/`V`/`Z` on macOS, `Ctrl+…` on Linux
  - `select: {in: <Locator>, value: open}` or `{in: <Locator>, label: Open}`
  - `drag: {from: <Locator>, to: <Locator>}`
  - `scroll: {target: <Locator>, x: 0, y: 300}` (or window scroll `{y: 400}`)
  - `upload: {into: <Locator>, files: [fixtures/sample.png]}`
- **Waiting & Assertions**:
  - `wait: {<inline Locator>, url: "/tasks", hidden: false, timeout: 10s}`
  - `pause: 500ms` (Go duration string: `ms`, `s`, `m`)
  - `expect: {<inline Locator>, url: "/tasks", hidden: false, value: "Open work"}`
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
