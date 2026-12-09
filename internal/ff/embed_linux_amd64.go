//go:build linux && amd64

package ff

import _ "embed"

//go:embed bin/ffmpeg_linux_amd64
var ffmpegBin []byte
