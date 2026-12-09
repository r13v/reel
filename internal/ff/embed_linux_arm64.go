//go:build linux && arm64

package ff

import _ "embed"

//go:embed bin/ffmpeg_linux_arm64
var ffmpegBin []byte
