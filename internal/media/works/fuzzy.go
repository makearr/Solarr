package works

import (
	"context"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/match"
)

// FuzzyHeld is the one held work a claimed title reads as by the second comparison (match.FuzzyKey), asked only when
// no title matched it as written. agrees refuses a title whose year or kind contradicts; two works are none.
func FuzzyHeld(ctx context.Context, reader library.SeriesReader, mediaType string, categoryID int64, claimed []string, agrees func(library.SeriesTitle) bool) (int64, bool) {
	keys := make([]string, len(claimed))
	for i, title := range claimed {
		keys[i] = match.FuzzyKey(title)
	}
	titles, err := reader.TitlesReading(ctx, mediaType, categoryID, match.FuzzyKey, keys)
	if err != nil {
		return 0, false
	}
	wanted := map[string]bool{}
	for _, key := range keys {
		wanted[key] = true
	}
	canonical := map[int64]string{}
	for _, held := range titles {
		if held.Canonical {
			canonical[held.WorkID] = match.FuzzyKey(held.Title)
		}
	}
	found := int64(0)
	for _, held := range titles {
		key := match.FuzzyKey(held.Title)
		// An alias that is only part of the work's own title names other works as well.
		if !wanted[key] || !agrees(held) || !held.Canonical && key != canonical[held.WorkID] && strings.Contains(canonical[held.WorkID], key) {
			continue
		}
		if found != 0 && found != held.WorkID {
			return 0, false
		}
		found = held.WorkID
	}
	return found, found != 0
}
