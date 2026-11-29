package adapters

import (
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// LibraryLookup finds a library by id; adapters.Categories is the real one.
type LibraryLookup interface {
	Category(id int64) (settings.Category, bool)
}

// RecycleAge is the source of how long the recycle bin keeps an entry: one instance-wide limit, not one per library.
type RecycleAge interface {
	RecycleBinMaxAge() time.Duration
}

// RecycleBinMaxAge is the instance's recycle bin age limit.
func (c Categories) RecycleBinMaxAge() time.Duration {
	return c.Cache.Snapshot().RecycleBinLimits().MaxAge()
}

// RecyclingFor is the recycling bin of the libraries a file belongs to: how long the instance keeps an entry, and
// empty folders removed only when every one of them says so. None means the defaults.
func RecyclingFor(libraries LibraryLookup, categoryIDs []int64) library.Recycling {
	var found []settings.FileManagement
	for _, id := range categoryIDs {
		if libraries == nil {
			break
		}
		if category, ok := libraries.Category(id); ok {
			found = append(found, category.FileManagement)
		}
	}
	if len(found) == 0 {
		found = []settings.FileManagement{settings.DefaultFileManagement}
	}
	recycling := library.Recycling{RemoveEmptyFolders: true, Retain: settings.DefaultRecycleBinLimits().MaxAge()}
	if source, ok := libraries.(RecycleAge); ok {
		recycling.Retain = source.RecycleBinMaxAge()
	}
	for _, fileManagement := range found {
		recycling.RemoveEmptyFolders = recycling.RemoveEmptyFolders && fileManagement.DeleteEmptyFolders
	}
	return recycling
}
