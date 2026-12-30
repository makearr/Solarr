package workcatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// CheckStore keeps the "wrong library" check's last answer across restarts, one for all categories of a library.
type CheckStore struct {
	Results  library.CheckResults
	Works    library.Works
	Settings *settings.Cache
}

var _ apiserver.LibraryCheckStore = CheckStore{}

// LoadLibraryCheck answers the stored result without the works a person has told the check to leave since.
func (s CheckStore) LoadLibraryCheck(ctx context.Context, categoryID int64) (apiserver.LibraryCheck, time.Time, bool, error) {
	encoded, at, found, err := s.Results.Get(ctx, s.Settings.Snapshot().LibraryOf(categoryID))
	if err != nil || !found {
		return apiserver.LibraryCheck{}, time.Time{}, false, err
	}
	var check apiserver.LibraryCheck
	if err := json.Unmarshal(encoded, &check); err != nil {
		return apiserver.LibraryCheck{}, time.Time{}, false, fmt.Errorf("workcatalog: stored check of library %d: %w", categoryID, err)
	}
	kept, err := s.Works.KeptWorkIDs(ctx)
	if err != nil {
		return apiserver.LibraryCheck{}, time.Time{}, false, err
	}
	check.Misplaced = slices.DeleteFunc(check.Misplaced, func(work apiserver.MisplacedWork) bool { return slices.Contains(kept, work.WorkID) })
	return check, at, true, nil
}

// SaveLibraryCheck implements apiserver.LibraryCheckStore.
func (s CheckStore) SaveLibraryCheck(ctx context.Context, categoryID int64, check apiserver.LibraryCheck, at time.Time) error {
	encoded, err := json.Marshal(check)
	if err != nil {
		return fmt.Errorf("workcatalog: encode check of library %d: %w", categoryID, err)
	}
	return s.Results.Save(ctx, s.Settings.Snapshot().LibraryOf(categoryID), encoded, at)
}
