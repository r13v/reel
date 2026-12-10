# reel

[![Release](https://github.com/r13v/reel/actions/workflows/release.yml/badge.svg)](https://github.com/r13v/reel/actions/workflows/release.yml)
[![Latest Release](https://img.shields.io/github/v/release/r13v/reel)](https://github.com/r13v/reel/releases/latest)
[![License: GPL-3.0](https://img.shields.io/badge/license-GPL--3.0-blue.svg)](#license)

Single-binary Go CLI for recording narrated 1080p60 walkthrough videos of web apps from a declarative YAML scene: PR reviews, product demos, release notes, bug reports, and tutorials. Uses your installed Google Chrome or Chromium (144+) and an embedded `ffmpeg` binary — no external `ffmpeg`, `ffprobe`, Node, Python, or Playwright required.

**[Website & Live Demo](https://r13v.github.io/reel/)** · **[Agent Setup Guide](https://raw.githubusercontent.com/r13v/reel/main/references/setup.md)** · **[Releases](https://github.com/r13v/reel/releases/latest)**

## Start here: copy this to your agent

Paste this prompt into Claude Code, Codex, Cursor, or any coding agent in your repository:

```text
Record a narrated walkthrough video using reel.
Read https://raw.githubusercontent.com/r13v/reel/main/references/setup.md and follow it step by step: install reel if missing, run `reel status` and `reel skill`, help me configure a voice provider safely without pasting API keys into chat, write the scene YAML, record, inspect out/review/, and deliver the video, subtitles, and transcript.
What to show:
```

## What you get

| Show the real app | Explain the code | Review-ready outputs |
|---|---|---|
| Live 1920×1080@60 capture in Chrome (`~/.reel/chrome` or `--attach`) | Title, section, end cards, and syntax-highlighted `git diff` slides | `video.mp4` (H.264 + AAC, BT.709, SAR 1:1, `-16 LUFS`, MP4 chapters) |
| Smooth cursor, click ripple ring, keystroke HUD, `hide` selectors | Render-time camera `zoom`, `highlight`, `dim`, and callouts | Separate `video.srt`, `video.vtt`, and chaptered `transcript.md` |
| Strict semantic locators (`role`+`name`, `testid`, `label`, `text`) | Content-hash cache for TTS audio and per-beat video renders | `out/review/report.md`, `report.json`, `sheet.png`, and beat frames |

```mermaid
flowchart LR
    A[Explore change] --> B[Write YAML]
    B --> C[Synthesize voice]
    C --> D[Capture 1080p60]
    D --> E[Render & review]
```

## Choose your voice

| Provider | Quality / use case | Credentials & default model |
|---|---|---|
| `gemini` | Recommended multilingual narration (e.g. `gemini-3.8-flash-tts`), free tier at [AI Studio](https://aistudio.google.com/apikey) | `reel config set gemini` or `GEMINI_API_KEY` + `GEMINI_TTS_MODEL` |
| `openai` | OpenAI TTS (`gpt-4o-mini-tts`) or local OpenAI-compatible servers (e.g. Kokoro via `base_url`) | `reel config set openai` or `OPENAI_API_KEY` / `OPENAI_BASE_URL` + `OPENAI_TTS_MODEL` |
| `elevenlabs` | ElevenLabs voices (`eleven_multilingual_v2` + account voice ID) | `reel config set elevenlabs` or `ELEVENLABS_API_KEY` + `ELEVENLABS_MODEL` |
| `say` | Free local offline dry runs on macOS | Built-in `/usr/bin/say` (no key) |
| `espeak` | Free local offline dry runs on Linux | `espeak-ng` in `PATH` (no key) |

`reel` does not hardcode TTS model IDs. Set a model in `voice.model`, via `reel config set <provider>`, or via its environment variable.

## Requirements

- macOS on Apple Silicon (`darwin/arm64`) or Linux (`linux/amd64`, `linux/arm64`)
- Installed Google Chrome 144+, or Chromium 144+ on Linux (override path on macOS or Linux with `REEL_CHROME_PATH`):
  - macOS: `/Applications/Google Chrome.app`
  - Linux: the first of `google-chrome`, `google-chrome-stable`, `chromium`, `chromium-browser` in `PATH`
  - Minimal Linux environments need system fonts installed (for example `fonts-dejavu-core` or `fonts-liberation`) so cards and callouts render text clearly.

## Installation

### Homebrew (macOS)

```bash
brew install --cask r13v/apps/reel
```

### One-line installer (macOS and Linux)

```bash
curl -fsSL https://github.com/r13v/reel/releases/latest/download/install.sh | sh
```

By default, `install.sh` verifies the archive SHA-256 checksum and installs `reel` into `~/.local/bin`. Set `REEL_INSTALL_DIR` to install into another directory.

### From source

Building from source requires Go 1.27+ and `nasm` (for `x264`). On Linux, run `./scripts/build-ff.sh` inside a musl container such as `alpine:3.21` to produce a statically linked `ffmpeg`:

```bash
./scripts/build-ff.sh
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o reel ./cmd/reel
```

## Setup & status

Check Chrome, embedded `ffmpeg`, profile lock state, config permissions, and all five TTS providers:

```bash
reel status
```

Configure a cloud or local API provider interactively in your terminal (keys are read silently without echo and saved with mode `0600` in `~/.reel/config.yaml`):

```bash
reel config set gemini
reel config set openai
reel config set elevenlabs
```

Update non-secret defaults, customize default colors, or remove a provider:

```bash
reel config set gemini --model gemini-3.8-flash-tts
reel config set openai --base-url http://127.0.0.1:8880/v1 --model kokoro
reel config theme --accent "#3b82f6" --background "#09090b" --text "#f8fafc"
reel config theme --reset
reel config unset gemini
reel config path
```

Configuration precedence: process environment > local `.env` > `~/.reel/config.yaml` (override config path with `REEL_CONFIG_PATH`).

## Updating

```bash
reel update
```

- When installed through Homebrew Cask, `reel update` runs `brew upgrade --cask r13v/apps/reel`.
- When installed through `install.sh`, `reel update` downloads and runs the latest `install.sh` against the current binary's directory.

## CLI

```bash
reel                                    # short help
reel --version                          # print version
reel status                             # check Chrome, ffmpeg, profile, config, theme, and TTS
reel config set|unset|theme|path ...    # manage ~/.reel/config.yaml (0600)
reel update                             # update reel to the latest release
reel skill                              # print full LLM-agent guide (SKILL.md)
reel browser [url]                      # open ~/.reel/chrome visibly for login/setup
reel preview [--attach] <scene.yaml>    # visible browser preview without TTS or recording
reel record [--attach] [--out <dir>] <scene.yaml>
                                        # TTS -> capture -> render -> out/review/
```

## Example

```bash
reel record examples/saved-views/scene.yaml
```

`examples/saved-views/scene.yaml` uses macOS `say`; on Linux, change `voice.provider` to `espeak` or an API provider (`gemini`, `openai`, `elevenlabs`).

## Releases

Pushing to `main` triggers `.github/workflows/release.yml`, which builds the embedded `ffmpeg` binaries for `darwin/arm64`, `linux/amd64`, and `linux/arm64`, verifies macOS and Linux, bumps the patch tag (`v0.1.0`, `v0.1.1`, ...), publishes the GitHub release artifacts via GoReleaser, and updates the Homebrew Cask in `r13v/homebrew-apps`. Repository releases require the `HOMEBREW_TAP_TOKEN` GitHub Actions secret with push access to `r13v/homebrew-apps`.

## License

GPL-3.0 (required because the embedded `ffmpeg` binary links static GPL `libx264`). `scripts/build-ff.sh` builds `ffmpeg` and `x264` from upstream sources, which are provided alongside releases.
