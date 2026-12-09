#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

case "$(uname -s)" in
  Darwin) OS=darwin ;;
  Linux)  OS=linux ;;
  *) echo "unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
  arm64|aarch64) ARCH=arm64 ;;
  x86_64|amd64)  ARCH=amd64 ;;
  *) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac

B="${BUILD_DIR:-/tmp/reel-ffbuild-${OS}-${ARCH}}"
P="$B/prefix"
OUT="$ROOT/internal/ff/bin/ffmpeg_${OS}_${ARCH}"

if [ "$OS" = "darwin" ]; then
  JOBS="$(sysctl -n hw.ncpu 2>/dev/null || echo 8)"
else
  JOBS="$(nproc 2>/dev/null || echo 4)"
fi

mkdir -p "$P" "$(dirname "$OUT")"
cd "$B"

if [ ! -d x264 ]; then
  git clone -q --depth 1 https://code.videolan.org/videolan/x264.git
fi

if [ ! -d ffmpeg-8.0 ]; then
  curl -fsSL https://ffmpeg.org/releases/ffmpeg-8.0.tar.xz | tar xJ
fi

if [ ! -f "$P/lib/libx264.a" ]; then
  (
    cd x264
    ./configure --prefix="$P" --enable-static --disable-cli --disable-opencl --enable-pic >/dev/null
    make -j"$JOBS" >/dev/null
    make install >/dev/null
  )
fi

cd ffmpeg-8.0
F="scale,fps,zoompan,overlay,format,color,anullsrc,amix,apad,atrim,aformat,aresample,adelay,loudnorm,freezedetect,silencedetect,tile,setsar,setparams,drawbox,fade,select,null,anull,trim,setpts,asetpts,split,asplit,crop,pad,concat,volume"
ENCODERS="libx264,aac,png,mjpeg,pcm_s16le,mov_text,wrapped_avframe"
EXTRA_FLAGS=()

if [ "$OS" = "darwin" ]; then
  F="${F},scale_vt"
  ENCODERS="${ENCODERS},h264_videotoolbox,aac_at"
  EXTRA_FLAGS+=(--enable-videotoolbox --enable-audiotoolbox)
else
  EXTRA_FLAGS+=(--extra-ldflags=-static)
fi

PKG_CONFIG_PATH="$P/lib/pkgconfig" ./configure \
  --prefix="$P" \
  --pkg-config-flags=--static \
  --disable-everything \
  --disable-autodetect \
  --disable-doc \
  --disable-network \
  --disable-ffplay \
  --disable-debug \
  --enable-gpl \
  --enable-libx264 \
  --enable-zlib \
  "${EXTRA_FLAGS[@]}" \
  --enable-protocol=file,pipe \
  --enable-demuxer=concat,image2,mov,wav,mp3,aiff,s16le,lavfi,image_jpeg_pipe,image_png_pipe,ogg,ffmetadata \
  --enable-muxer=mp4,mov,wav,image2,null,s16le,ipod \
  --enable-decoder=mjpeg,png,h264,aac,mp3float,mp3,pcm_s16le,pcm_s16be,pcm_f32le,pcm_u8,opus,vorbis,wrapped_avframe,rawvideo \
  --enable-encoder="$ENCODERS" \
  --enable-parser=h264,aac,mjpeg,png,mpegaudio \
  --enable-bsf=h264_mp4toannexb,aac_adtstoasc \
  --enable-indev=lavfi \
  --enable-filter="$F" >/dev/null

make -j"$JOBS" >/dev/null 2>&1
make install >/dev/null

cp "$P/bin/ffmpeg" "$OUT"
chmod 0755 "$OUT"
if [ -n "${HOST_UID:-}" ] && [ -n "${HOST_GID:-}" ]; then
  chown "$HOST_UID:$HOST_GID" "$(dirname "$OUT")" "$OUT"
fi

ls -lh "$OUT"
if [ "$OS" = "darwin" ]; then
  otool -L "$OUT"
else
  if command -v file >/dev/null 2>&1; then
    file "$OUT"
  fi
  if readelf -l "$OUT" | grep -q 'INTERP'; then
    echo "ERROR: Linux ffmpeg binary is dynamically linked!" >&2
    readelf -l "$OUT" >&2
    exit 1
  fi
fi
