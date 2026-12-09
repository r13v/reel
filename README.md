# reel

Single-binary Go tool for recording narrated 1080p60 PR walkthrough videos from a YAML scene file.

## Requirements

- macOS on Apple Silicon (`darwin/arm64`)
- Installed Google Chrome 144+ (`/Applications/Google Chrome.app`)
- No external `ffmpeg`, `ffprobe`, Node, Python, or Playwright installation is required. `reel` embeds a stripped `ffmpeg` 8.0 binary built with static `libx264` via `go:embed`.

## Installation

### Homebrew (recommended)

```bash
brew install --cask r13v/apps/reel
```

### One-line installer

```bash
curl -fsSL https://github.com/r13v/reel/releases/latest/download/install.sh | sh
```

By default, `install.sh` verifies the archive SHA-256 checksum and installs `reel` into `~/.local/bin`. Set `REEL_INSTALL_DIR` to install into another directory.

### From source

Building from source requires Go 1.27+ and `nasm` (for `x264`):

```bash
./scripts/build-ff.sh
go build -trimpath -ldflags="-s -w" -o reel ./cmd/reel
```

## Updating

Run `reel update` to install the latest release:

```bash
reel update
```

- When `reel` is installed through Homebrew Cask, `reel update` runs `brew upgrade --cask r13v/apps/reel`.
- When `reel` is installed through `install.sh`, `reel update` downloads and runs the latest `install.sh` against the current binary's directory.

## Usage

```bash
reel                                    # short help
reel --version                          # print version
reel update                             # update reel to the latest release
reel skill                              # print full LLM-agent guide (SKILL.md)
reel browser [url]                      # open ~/.reel/chrome visibly for login/setup
reel preview [--attach] <scene.yaml>    # visible browser preview without TTS or recording
reel record [--attach] [--out <dir>] <scene.yaml>
                                        # TTS -> capture -> render -> out/review/
```

Outputs in `out/` (or `--out`):
- `video.mp4` — 1920×1080, 60fps, H.264 + AAC, BT.709, SAR 1:1, MP4 chapters
- `video.srt`, `video.vtt` — separate subtitle tracks
- `transcript.md` — chaptered timed transcript
- `review/report.md`, `review/report.json`, `review/sheet.png`, `review/beats/`

## Example

```bash
reel record examples/saved-views/scene.yaml
```

## Releases

Pushing to `main` triggers `.github/workflows/release.yml`, which verifies the repository, bumps the patch tag (`v0.1.0`, `v0.1.1`, ...), publishes the GitHub release artifacts via GoReleaser, and updates the Homebrew Cask in `r13v/homebrew-apps`. Repository releases require the `HOMEBREW_TAP_TOKEN` GitHub Actions secret with push access to `r13v/homebrew-apps`.

## License

GPL-3.0 (required because the embedded `ffmpeg` binary links static GPL `libx264`). `scripts/build-ff.sh` builds `ffmpeg` and `x264` from upstream sources, which are provided alongside releases.
