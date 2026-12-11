package settings

import (
	"context"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/config"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// KeyVideoPerceptualHash switches the background Stash phash of video files on or off; on by default.
const KeyVideoPerceptualHash = "scan.video_phash"

// VideoPerceptualHash is whether the probe sweep takes each video's Stash phash: on unless an administrator turned it off, and while previews are on.
func (s *Snapshot) VideoPerceptualHash() bool {
	return s.policyBool(KeyVideoPerceptualHash, true) || s.VideoPreviews()
}

// SetVideoPerceptualHash turns the hashing on or off; hashes already stored stay and still serve the duplicate finder.
func (c *Cache) SetVideoPerceptualHash(ctx context.Context, cl clock.Clock, enabled bool) error {
	return c.setPolicies(ctx, cl, map[string]string{KeyVideoPerceptualHash: boolPolicy(enabled)})
}

// KeyVideoParallelFiles is how many video files the hash backfill reads at once.
const KeyVideoParallelFiles = "scan.video_parallel_files"

// Bounds of the parallel hash reads: one reads as the backfill always did; more is for a local disk, not a network share.
const (
	DefaultVideoParallelFiles = 2
	MaxVideoParallelFiles     = 8
)

// VideoParallelFiles is how many videos the hashing reads at once, kept within its bounds.
func (s *Snapshot) VideoParallelFiles() int {
	return int(min(MaxVideoParallelFiles, max(1, s.policyInt(KeyVideoParallelFiles, DefaultVideoParallelFiles))))
}

// SetVideoHashingTuning stores the parallel reads a person chose; nil keeps them.
func (c *Cache) SetVideoHashingTuning(ctx context.Context, cl clock.Clock, parallelFiles *int) error {
	var problems config.Problems
	changes := map[string]string{}
	if parallelFiles != nil {
		if *parallelFiles < 1 || *parallelFiles > MaxVideoParallelFiles {
			problems = append(problems, config.Problem{Path: KeyVideoParallelFiles, Value: strconv.Itoa(*parallelFiles), Expectation: "1 to 8"})
		}
		changes[KeyVideoParallelFiles] = strconv.Itoa(*parallelFiles)
	}
	if len(problems) > 0 {
		return problems
	}
	if len(changes) == 0 {
		return nil
	}
	return c.setPolicies(ctx, cl, changes)
}

// KeyVideoPreviews switches the preview pictures made from the frames the hashing reads.
const KeyVideoPreviews = "scan.video_previews"

// VideoPreviews is whether the probe sweep makes a single frame and a thumbnail sheet of each video; off unless turned on.
func (s *Snapshot) VideoPreviews() bool { return s.policyBool(KeyVideoPreviews, false) }

// SetVideoPreviews turns the previews on or off. On, it turns the hashing on too, since both read the same frames and
// the hashing then costs next to nothing; off leaves the hashing as it is and the pictures made stay.
func (c *Cache) SetVideoPreviews(ctx context.Context, cl clock.Clock, enabled bool) error {
	changes := map[string]string{KeyVideoPreviews: boolPolicy(enabled)}
	if enabled {
		changes[KeyVideoPerceptualHash] = boolPolicy(true)
	}
	return c.setPolicies(ctx, cl, changes)
}
