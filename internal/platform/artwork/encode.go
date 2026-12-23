package artwork

import "image"

// encodeQuality is a common sane default for photographic lossy WebP and JPEG --
// visually indistinguishable from the source at a fraction of PNG's size.
const encodeQuality = 82

// jpegQuality keeps an embedded 1000px cover near 150 KB per file.
const jpegQuality = 88

// EncodeJPEG writes img as JPEG, the picture format every audio player reads from a file's tags.
func EncodeJPEG(img image.Image) ([]byte, error) { return EncodeAt(img, FormatJPEG, jpegQuality) }
