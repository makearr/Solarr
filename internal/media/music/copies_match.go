package music

import (
	"time"

	"github.com/makearr/Solarr/internal/importing/inspect"
)

// copyDrift is how far two files of one recording may differ.
const copyDrift = 2 * time.Second

// repeatedTracks pairs each file that is a second copy of a track with its original: named as a copy, and claiming
// no other place or length. "Interlude (2)" at another track number is a track of its own.
func repeatedTracks(locals []LocalTrack) map[int]int {
	relPaths := make([]string, len(locals))
	for index, local := range locals {
		relPaths[index] = local.Path
	}
	copies := inspect.Copies(relPaths)
	for index, original := range copies {
		one, other := locals[index], locals[original]
		apart := (one.Duration - other.Duration).Abs()
		if one.Disc != other.Disc || one.Track != other.Track || one.Duration > 0 && other.Duration > 0 && apart > copyDrift {
			delete(copies, index)
		}
	}
	return copies
}

// albumFiles counts the files of a folder that are tracks, second copies left out.
func albumFiles(relPaths []string) int {
	return len(relPaths) - len(inspect.Copies(relPaths))
}
