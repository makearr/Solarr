package probe

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// Wanted says which facts of a batch of files are asked for.
type Wanted struct{ StashPhash, Previews, Fingerprint bool }

// Facts is what another instance knows of one file: nil or empty where it knows nothing.
type Facts struct {
	StashPhash  *uint64
	Fingerprint []uint32
	Preview     mediatool.Preview
}

// PeerFacts is what paired instances computed of the same files.
type PeerFacts interface {
	Facts(ctx context.Context, mediaObjectIDs []int64, want Wanted) map[int64]Facts
}

// borrow records what peers know of a batch and returns the files that then need no reading; a file it could only
// partly answer for has the answered part taken out of its entry.
func (j *Job) borrow(ctx context.Context, pass int, batch []library.UnmeasuredFile) map[int64]bool {
	if j.peers == nil || len(batch) == 0 {
		return nil
	}
	_, previews, _ := j.picturesWanted()
	var want Wanted
	switch pass {
	case stashPhashPass:
		want = Wanted{StashPhash: true}
	case phashPass:
		want = Wanted{StashPhash: true, Previews: previews}
	case audioFingerprintPass:
		want = Wanted{Fingerprint: true}
	default:
		return nil
	}
	ids := make([]int64, len(batch))
	for at, file := range batch {
		ids[at] = file.MediaObjectID
	}
	facts := j.peers.Facts(ctx, ids, want)
	done := map[int64]bool{}
	for at := range batch {
		file := &batch[at]
		fact, found := facts[file.MediaObjectID]
		if !found {
			continue
		}
		satisfied, err := j.takeFacts(ctx, pass, file, fact, previews)
		if err != nil {
			j.logger.WarnContext(ctx, "keep a peer's file facts failed", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
			continue
		}
		if satisfied {
			done[file.MediaObjectID] = true
		}
	}
	return done
}

func (j *Job) takeFacts(ctx context.Context, pass int, file *library.UnmeasuredFile, fact Facts, previews bool) (bool, error) {
	if pass == audioFingerprintPass {
		if len(fact.Fingerprint) == 0 {
			return false, nil
		}
		return true, j.physical.SetAudioFingerprint(ctx, file.MediaObjectID, fact.Fingerprint)
	}
	needsPhash := pass == stashPhashPass || file.NeedsPhash
	if needsPhash {
		if fact.StashPhash == nil {
			return false, nil
		}
		if err := j.physical.RecordStashPhash(ctx, *file, *fact.StashPhash, true, j.clock.Now()); err != nil {
			return false, err
		}
		file.NeedsPhash = false
		if pass == stashPhashPass {
			j.stashTaken.Store(true)
		}
	}
	if pass == stashPhashPass || !previews {
		return true, nil
	}
	if len(fact.Preview.Frame) == 0 && len(fact.Preview.Sheet) == 0 {
		return false, nil
	}
	return true, j.keepPreview(ctx, file.MediaObjectID, fact.Preview)
}
