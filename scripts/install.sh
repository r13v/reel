#!/bin/sh
set -eu

fail() { printf 'reel install: %s\n' "$*" >&2; exit 1; }

case "$(uname -s)" in
  Darwin)
    os=darwin
    case "$(uname -m)" in
      arm64|aarch64) arch=arm64 ;;
      *) fail "unsupported macOS architecture $(uname -m) (reel supports darwin/arm64)" ;;
    esac
    sha_tool=shasum
    sha256() { shasum -a 256 "$1"; }
    ;;
  Linux)
    os=linux
    case "$(uname -m)" in
      x86_64|amd64) arch=amd64 ;;
      arm64|aarch64) arch=arm64 ;;
      *) fail "unsupported Linux architecture $(uname -m) (reel supports linux/amd64 and linux/arm64)" ;;
    esac
    sha_tool=sha256sum
    sha256() { sha256sum "$1"; }
    ;;
  *) fail 'macOS (arm64) or Linux (amd64/arm64) is required' ;;
esac

for tool in curl tar awk install mktemp "$sha_tool"; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is required"
done
[ -n "${REEL_INSTALL_DIR:-}" ] || [ -n "${HOME:-}" ] || fail 'HOME is required'

archive="reel_${os}_${arch}.tar.gz"
base="${REEL_RELEASE_BASE_URL:-https://github.com/r13v/reel/releases/latest/download}"
base="${base%/}"
tmp="$(mktemp -d)"
stage=''
cleanup() {
  [ -z "$stage" ] || { [ ! -f "$stage" ] || rm "$stage"; }
  rm -r "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt"
curl -fsSL "$base/$archive" -o "$tmp/$archive"
expected="$(awk -v name="$archive" '$2 == name { print $1; exit }' "$tmp/checksums.txt")"
case "$expected" in
  ''|*[!0-9a-fA-F]*) fail 'invalid archive checksum' ;;
esac
[ "${#expected}" -eq 64 ] || fail 'invalid archive checksum'
actual="$(sha256 "$tmp/$archive" | awk '{ print $1 }')"
[ "$actual" = "$expected" ] || fail 'archive checksum mismatch'

tar -xzf "$tmp/$archive" -C "$tmp"
[ -f "$tmp/reel" ] || fail 'release archive is incomplete'

install_dir="${REEL_INSTALL_DIR:-$HOME/.local/bin}"
install -d -m 755 "$install_dir"
[ ! -d "$install_dir/reel" ] || fail 'install target is a directory'
stage="$(mktemp "$install_dir/.reel.XXXXXX")"
install -m 755 "$tmp/reel" "$stage"
mv "$stage" "$install_dir/reel"
stage=''

printf 'reel installed at %s/reel\n' "$install_dir"
case ":${PATH:-}:" in
  *":$install_dir:"*) ;;
  *) printf 'Add %s to PATH to run reel.\n' "$install_dir" ;;
esac
