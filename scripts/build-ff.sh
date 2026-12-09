#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
B="${BUILD_DIR:-/tmp/reel-ffbuild}"
P="$B/prefix"
OUT="$ROOT/internal/ff/bin/ffmpeg"
JOBS="$(sysctl -n hw.ncpu 2>/dev/null || echo 8)"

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
F="scale,fps,zoompan,overlay,format,color,anullsrc,amix,apad,atrim,aformat,aresample,adelay,loudnorm,freezedetect,silencedetect,tile,setsar,setparams,drawbox,fade,select,null,anull,trim,setpts,asetpts,split,asplit,crop,pad,concat,volume,scale_vt"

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
  --enable-videotoolbox \
  --enable-audiotoolbox \
  --enable-protocol=file,pipe \
  --enable-demuxer=concat,image2,mov,wav,mp3,aiff,s16le,lavfi,image_jpeg_pipe,image_png_pipe,ogg,ffmetadata \
  --enable-muxer=mp4,mov,wav,image2,null,s16le,ipod \
  --enable-decoder=mjpeg,png,h264,aac,mp3float,mp3,pcm_s16le,pcm_s16be,pcm_f32le,pcm_u8,opus,vorbis,wrapped_avframe,rawvideo \
  --enable-encoder=libx264,h264_videotoolbox,aac,aac_at,png,mjpeg,pcm_s16le,mov_text,wrapped_avframe \
  --enable-parser=h264,aac,mjpeg,png,mpegaudio \
  --enable-bsf=h264_mp4toannexb,aac_adtstoasc \
  --enable-indev=lavfi \
  --enable-filter="$F" >/dev/null

make -j"$JOBS" >/dev/null 2>&1
make install >/dev/null

cp "$P/bin/ffmpeg" "$OUT"
chmod 0755 "$OUT"
ls -lh "$OUT"
otool -L "$OUT"
