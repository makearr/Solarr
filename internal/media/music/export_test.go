package music

import (
	"context"
	"fmt"
	"reflect"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// AfterRecordOf is the hook a consumer gives the shared one.
func AfterRecordOf(c Consumer) func(context.Context, works.Recorded) error { return c.afterRecord }

// UnitMatchLosses runs one folder's files through the in-place passes and names whatever of the batch result its
// UnitMatch does not carry: the links and their tracks, the queue, the attempts.
func UnitMatchLosses(ctx context.Context, m Matcher, root settings.RootFolder, categoryID int64, observed []scan.Observed) []string {
	ids := make([]int64, len(observed))
	for i := range ids {
		ids[i] = int64(1000 + i)
	}
	out := m.matchInPlace(ctx, inPlaceRequest{categoryID: categoryID, root: root, observed: observed, mediaObjectIDs: ids, at: 1})
	unit := out.unitMatch()
	var losses []string
	lose := func(relPath, format string, args ...any) {
		losses = append(losses, relPath+": "+fmt.Sprintf(format, args...))
	}
	linkOf, queuedAt := map[int]int{}, map[int]int{}
	// A work is created as the first link naming it says.
	firstLink := map[string]library.WorkLink{}
	for k, index := range out.linkIndexes {
		linkOf[index] = k
		if key := out.links[k].Provider + "|" + out.links[k].ExternalID; firstLink[key].Provider == "" {
			firstLink[key] = out.links[k]
		}
	}
	for q, index := range out.queuedIndexes {
		queuedAt[index] = q
	}
	attempts := map[int64]library.Attempt{}
	for _, attempt := range out.attempts() {
		attempts[attempt.MediaObjectID] = attempt
	}
	for i, one := range observed {
		relPath := one.File.RelPath
		file := unit.Files[relPath]
		k, linked := linkOf[i]
		switch {
		case linked && file.Work == nil:
			lose(relPath, "link %+v lost", out.links[k])
		case linked:
			link := out.links[k]
			if file.Work.External.Provider != link.Provider || file.Work.External.ExternalID != link.ExternalID || !reflect.DeepEqual(file.Work.Edition, link.Edition) {
				lose(relPath, "work %+v, link %+v", *file.Work, link)
			}
			if named := firstLink[link.Provider+"|"+link.ExternalID]; file.Work.Work != named.Work || file.Work.External.Confidence != named.Confidence {
				lose(relPath, "work named %+v, the first link %+v", *file.Work, named)
			}
			if file.Work.Lead != out.unverifiedArtist || file.Work.Lead != "" && link.Provider != ProviderLocalAlbum {
				lose(relPath, "lead %q, want %q", file.Work.Lead, out.unverifiedArtist)
			}
			want, got := out.trackFiles[k], trackFileOf(ids[i], relPath, *file.Claim)
			want.RelPath, got.RelPath = "", ""
			if got != want {
				lose(relPath, "track %+v, want %+v", got, want)
			}
		case file.Work != nil:
			lose(relPath, "work %+v for a file not linked", *file.Work)
		}
		q, queued := queuedAt[i]
		switch {
		case queued && (!file.Unplaced || !reflect.DeepEqual(file.Candidates, out.queued[q].Candidates) || file.Retry != out.unanswered[i]):
			lose(relPath, "queued %+v as %+v", out.queued[q], file)
		case !queued && file.Unplaced:
			lose(relPath, "unplaced but not queued")
		case !queued && !linked && !file.Retry:
			lose(relPath, "neither linked nor queued, yet no retry")
		}
		attempt, found := attempts[ids[i]]
		if found != (len(file.Passes) > 0) || found && (!reflect.DeepEqual(attempt.Passes, file.Passes) || attempt.Outcome != outcomeOf(file)) {
			lose(relPath, "attempt %+v, file %+v", attempt, file)
		}
	}
	return losses
}

// outcomeOf is how the shared consumer ends a file's attempt.
func outcomeOf(file batch.FileMatch) string {
	switch {
	case file.Retry:
		return library.AttemptRetry
	case file.Work != nil && !file.Work.External.Local() && !file.Unplaced:
		return library.AttemptIdentified
	}
	return library.AttemptQueued
}
