package transcode

import "strings"

// CanKeepFramesOnGPU says the engine can also decode, so a conversion keeps frames on the device from decoding to
// encoding (the player's own path is narrower: CanDecodeOnGPU).
func CanKeepFramesOnGPU(engine Accel) bool {
	return engine == QSV || engine == VAAPI || engine == NVENC
}

// HardwareDecodable says the GPU engines' decoders take a source of this codec and bit depth; anything else (10-bit H.264,
// an unknown codec) is decoded on the CPU and uploaded.
func HardwareDecodable(codec string, bitDepth int) bool {
	if bitDepth == 0 {
		bitDepth = 8
	}
	switch strings.ToLower(codec) {
	case "h264", "avc", "mpeg2video", "vc1", "mpeg4":
		return bitDepth <= 8 && strings.ToLower(codec) != "mpeg4"
	case "hevc", "h265", "vp9", "av1":
		return bitDepth <= 10
	}
	return false
}
