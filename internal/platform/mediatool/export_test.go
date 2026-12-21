package mediatool

import (
	"math/bits"
)

// PerceptualDistance is the number of bits two perceptual hashes differ in; under about 10 of 64 is the same video.
func PerceptualDistance(a, b uint64) int { return bits.OnesCount64(a ^ b) }
