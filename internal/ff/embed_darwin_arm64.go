//go:build darwin && arm64

package ff

import _ "embed"

//go:embed bin/ffmpeg_darwin_arm64
var ffmpegBin []byte
