package fsx

import (
	"math"
	"testing"
)

func TestBlockBytes_SaturatesInsteadOfWrapping(t *testing.T) {
	for _, tc := range []struct {
		blocks    uint64
		blockSize int64
		want      int64
	}{{10, 4096, 40960}, {math.MaxUint64, 4096, math.MaxInt64}, {math.MaxInt64/4096 + 1, 4096, math.MaxInt64}, {5, 0, 0}} {
		if got := blockBytes(tc.blocks, tc.blockSize); got != tc.want {
			t.Errorf("blockBytes(%d, %d) = %d, want %d", tc.blocks, tc.blockSize, got, tc.want)
		}
	}
}
