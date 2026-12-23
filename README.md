# reel

**Record narrated 60fps walkthrough videos of any web app from one YAML file.**

Your coding agent writes the scene. `reel` drives real Chrome, synthesizes voiceover, adds a smooth cursor, click rings, key HUD, camera zoom, chapters, subtitles, and an automated review report — from a single Go binary with embedded `ffmpeg`.

[![Release](https://github.com/r13v/reel/actions/workflows/release.yml/badge.svg)](https://github.com/r13v/reel/actions/workflows/release.yml)
[![Latest Release](https://img.shields.io/github/v/release/r13v/reel)](https://github.com/r13v/reel/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](#license)

**[Website & Live Demo](https://r13v.github.io/reel/)** · **[Agent Setup Guide](https://raw.githubusercontent.com/r13v/reel/main/references/setup.md)** · **[Releases](https://github.com/r13v/reel/releases/latest)**

https://github.com/user-attachments/assets/66edd9da-83fa-4f87-962f-b078b4245f1f

*Recorded by `reel` itself with Gemini 3.8 Flash TTS (`Kore`) — 12.87s, 1080p60, `-16.0 LUFS`, 4 MP4 chapters, SRT/VTT ([watch with subtitles](https://r13v.github.io/reel/#demo)).*

## Why reel?

- **Reproducible, not one-take:** UI changed or wording off? Edit one YAML line and re-run `reel record` — content-hash caches for TTS and per-beat renders rebuild only what changed. No Loom retakes.
- **Built for coding agents:** `reel skill` prints the full scene schema, strict semantic locators (`role`+`name`, `testid`, `label`, `text`) fail fast with candidates, and every run outputs `out/review/` (`report.md`, contact sheet `sheet.png`, loudness & `>4s` freeze checks) so your agent verifies the video before handing it to you.
- **Real Chrome, real polish:** Live 60fps capture at 1920×1080 or as any Playwright device (phone, tablet, touch) (`~/.reel/chrome` or `--attach`), smooth cursor, click ripple ring, keystroke HUD, `hide` selectors, render-time camera `zoom`/`highlight`/`dim`, callouts, title/section/end cards, and syntax-highlighted `git diff` slides.
- **Zero media toolchain:** Single Go binary with embedded `ffmpeg` — no external `ffmpeg`, `ffprobe`, Node, Python, or Playwright.

## Start in 30 seconds

### Paste this to your coding agent

Works in Claude Code, Codex, Cursor, or any terminal agent. API keys are never pasted into chat.

```text
Record a narrated walkthrough video using reel.
Read https://raw.githubusercontent.com/r13v/reel/main/references/setup.md and follow it step by step: install reel if missing, run `reel status` and `reel skill`, help me configure a voice provider safely without pasting API keys into chat, write the scene YAML, record, inspect out/review/, and deliver the video, subtitles, and transcript.
What to show:
```

Good things to put after `What to show:`:
- *PR walkthrough:* `"Walk through my current branch diff and demo the new Saved Views filter on http://localhost:3000"`
- *Product / release demo:* `"Record a 30s demo of the onboarding flow on https://staging.example.com for release notes"`
- *Bug report:* `"Reproduce the checkout timeout on http://localhost:3000/cart and highlight the error banner"`

### Or install directly

**Homebrew (macOS Apple Silicon):**

```bash
brew trust r13v/apps    # once: Homebrew loads casks only from trusted third-party taps
brew install --cask r13v/apps/reel
```

Update with `reel update` or `brew upgrade --cask r13v/apps/reel`.

**macOS & Linux (one-line installer):**

```bash
curl -fsSL https://github.com/r13v/reel/releases/latest/download/install.sh | sh
```

Verifies the archive SHA-256 checksum and installs `reel` into `~/.local/bin` (override with `REEL_INSTALL_DIR`). Update anytime with `reel update`.

> **Requirements:** macOS (`darwin/arm64`) or Linux (`linux/amd64`, `linux/arm64`) + Google Chrome 144+ (or Chromium 144+ on Linux; override path with `REEL_CHROME_PATH`). Minimal Linux environments need system fonts such as `fonts-dejavu-core` or `fonts-liberation`.

## What a scene looks like

One short YAML file drives the browser, narration, camera, callouts, chapters, subtitles, and transcript:

```yaml
title: Saved Views Demo
url: http://localhost:3000/tasks
voice:
  provider: gemini
  voice: Kore
  model: gemini-3.8-flash-tts
beats:
  - card: { kind: title, title: Saved Views }
    chapter: Intro
    duration: 1.8s
  - chapter: Filter
    say: Filter down to open tasks with a single click.
    do:
      - click: { role: button, name: Open only }
      - wait: { text: "3 tasks · Open only" }
    camera:
      zoom: { css: "#count", scale: 1.6 }
      highlight: { css: "#count" }
  - chapter: Save view
    say: Now save this view so the team can jump straight back to it.
    do:
      - click: { role: button, name: Save view }
      - type: { into: { label: View name }, text: Open work }
      - key: Enter
      - expect: { text: Open work }
    callout:
      text: Saved view badge appears in the toolbar
      target: { text: Open work }
```

Try the bundled example locally (uses macOS `say`; on Linux, switch `voice.provider` to `espeak` or an API provider):

```bash
reel record examples/saved-views/scene.yaml
```

<details>
<summary>What <code>reel record</code> outputs (MP4, subtitles, transcript &amp; automated review)</summary>

```text
$ reel record saved-views.yaml
[tts] 3/3 beats ready (3 cached)
[capture] recording 5 beats...
[render] encoding video.mp4, subtitles, and transcript...
[render] done (0/5 beat clips cached)
[review] analyzing out/video.mp4...
video:      out/video.mp4 (12.87s, 1920x1080, SAR 1:1, avc1+mp4a, bt709=true, 4 chapters)
loudness:   I=-16.02 LUFS (target -16.0), TP=-4.21 dBTP, LRA=6.40 LU
freezes>4s: 0
subtitles:  out/video.srt, out/video.vtt
transcript: out/transcript.md
review:     out/review/report.md (sheet: out/review/sheet.png)
```

</details>

## Voices

| Provider | Quality / use case | Setup & model |
|---|---|---|
| `gemini` | **Recommended** multilingual narration (e.g. `gemini-3.8-flash-tts`), free tier at [AI Studio](https://aistudio.google.com/apikey) | `reel config set gemini` or `GEMINI_API_KEY` + `GEMINI_TTS_MODEL` |
| `openai` | OpenAI TTS (`gpt-4o-mini-tts`) or local OpenAI-compatible servers (e.g. Kokoro via `base_url`) | `reel config set openai` or `OPENAI_API_KEY` / `OPENAI_BASE_URL` + `OPENAI_TTS_MODEL` |
| `elevenlabs` | ElevenLabs voices (`eleven_multilingual_v2` + account voice ID) | `reel config set elevenlabs` or `ELEVENLABS_API_KEY` + `ELEVENLABS_MODEL` |
| `say` | Free local offline dry runs on macOS | Built-in `/usr/bin/say` (no key) |
| `espeak` | Free local offline dry runs on Linux | `espeak-ng` in `PATH` (no key) |

`reel config set <provider>` runs interactively in your terminal, reads keys silently without echo, and writes `~/.reel/config.yaml` with mode `0600`. `reel` never hardcodes TTS model IDs — set them in `voice.model`, via `reel config set`, or via environment variables (`env > .env > ~/.reel/config.yaml`, override path with `REEL_CONFIG_PATH`).

## Reference

<details>
<summary>CLI commands, configuration &amp; theming</summary>

```bash
reel                                    # short help
reel --version                          # print version
reel status                             # check Chrome, ffmpeg, profile, config, theme, and TTS
reel config set|unset|theme|path ...    # manage ~/.reel/config.yaml (0600)
reel update                             # update reel (Homebrew Cask or install.sh)
reel skill                              # print full LLM-agent guide (SKILL.md)
reel skill references/voices.md         # print a reference that SKILL.md points to
reel browser [url]                      # open ~/.reel/chrome visibly for login/setup
reel preview [--attach] [--out <dir>] <scene.yaml>
                                        # visible browser preview without TTS or recording
reel record [--attach] [--out <dir>] <scene.yaml>
                                        # TTS -> capture -> render -> out/review/
```

Configuration examples:

```bash
reel config set gemini --model gemini-3.8-flash-tts
reel config set openai --base-url http://127.0.0.1:8880/v1 --model kokoro
reel config theme --accent "#3b82f6" --background "#09090b" --text "#f8fafc"
reel config theme --reset
reel config unset gemini
reel config path
```

</details>

<details>
<summary>Building from source</summary>

Requires Go 1.27+ and `nasm` (for `x264`). On Linux, run `./scripts/build-ff.sh` inside a musl container such as `alpine:3.21` to produce a statically linked `ffmpeg`:

```bash
./scripts/build-ff.sh
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o reel ./cmd/reel
```

In a git worktree, run `mise run ff-from-main` to copy the `ffmpeg` binaries from the main checkout instead of building them again.

</details>

## License

The code of `reel` is under the [MIT License](LICENSE). The release binary embeds `ffmpeg` with `libx264`, which is under GPL-3.0. Its source code: [ffmpeg](https://ffmpeg.org/releases/ffmpeg-8.0.tar.xz), [x264](https://code.videolan.org/videolan/x264/-/tree/0480cb05fa188d37ae87e8f4fd8f1aea3711f7ee), and [the build script](scripts/build-ff.sh). [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES) has the licenses of all bundled software.
