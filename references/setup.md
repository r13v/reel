# reel — Agent Onboarding & Recording Guide

Follow these steps to install `reel`, verify the environment, configure narration safely, and record a narrated 60fps walkthrough video (PR review, product demo, release notes, bug report, or tutorial).

## 1. Check or Install `reel`

Check whether `reel` is already installed:

```bash
command -v reel && reel --version
```

If `reel` is not installed, install it for the current platform:

- **macOS (Homebrew Cask):**
  ```bash
  brew trust r13v/apps
  brew install --cask r13v/apps/reel
  ```
  Homebrew loads casks only from trusted third-party taps, so `brew trust` runs once before the first install or update.
- **macOS or Linux (one-line installer):**
  ```bash
  curl -fsSL https://github.com/r13v/reel/releases/latest/download/install.sh | sh
  ```

`reel` requires Google Chrome 144+, or Chromium 144+ on Linux (`darwin/arm64`, `linux/amd64`, or `linux/arm64`). Do not install `ffmpeg`, `ffprobe`, Node, Python, or Playwright — `reel` embeds its own `ffmpeg` binary.

## 2. Check Runtime Status

Run `reel status` to inspect Chrome, embedded `ffmpeg`, the `~/.reel/chrome` profile, `~/.reel/config.yaml`, and all TTS providers:

```bash
reel status
```

If `chrome` fails, ask the user to install or upgrade Google Chrome (or Chromium on Linux) to version 144+ (or set `REEL_CHROME_PATH`).

## 3. Read the Full Scene Schema & Rules

Run `reel skill` before writing any YAML scene file:

```bash
reel skill
```

Follow the YAML schema, strict locators, pacing rules, camera guidance, and voice options printed by `reel skill`.

## 4. Configure Narration Safely

If no preferred TTS provider is ready in `reel status`, explain the options to the user:

- **`gemini` (recommended):** Gemini 3.8 Flash TTS (`gemini-3.8-flash-tts`). Highest multilingual quality (automatic language detection from `say`), free tier available at `https://aistudio.google.com/apikey`.
- **`openai`:** OpenAI TTS (`gpt-4o-mini-tts`) or a local OpenAI-compatible server such as Kokoro (`base_url`).
- **`elevenlabs`:** ElevenLabs voice ID + multilingual model (for example `eleven_multilingual_v2`).
- **`say` (macOS) / `espeak` (Linux via `espeak-ng`):** Free offline local voices for dry runs.

**Security rule:** NEVER ask the user to paste an API key into chat, and NEVER read or print `~/.reel/config.yaml` or `.env`. Ask the user to run the interactive setup command in their own terminal:

```bash
reel config set gemini
```

(Or `reel config set openai` / `reel config set elevenlabs`.) After the user completes setup, re-run `reel status` to confirm the provider shows `ready`.

## 5. Record, Inspect, and Deliver

1. Explore what the video must show (a PR, a feature, a flow, or a bug) and confirm the app URL (use `reel browser <url>` if manual login into `~/.reel/chrome` is required, or `--attach` for an existing Chrome session). For a repeatable login, such as in CI, set `auth` in the scene: `headers` with `${VAR}` values, or a Playwright `storageState` file.
2. Write the scene YAML using semantic locators (`role`+`name`, `testid`, `label`), short spoken beats, chapters, and diff/title cards where helpful.
3. Run `reel record <scene.yaml>` (or `reel record --out <dir> <scene.yaml>`).
4. Inspect `out/review/report.md` (loudness near `-16 LUFS`, zero static freezes `> 4s`, beat alignment) and visually check `out/review/sheet.png` and `out/review/beats/`.
5. Fix any framing, timing, or selector issues and re-run `reel record` (cached TTS and unchanged beat renders are reused automatically).
6. Deliver `out/video.mp4`, `out/video.srt`, `out/video.vtt`, and `out/transcript.md` to the user.
