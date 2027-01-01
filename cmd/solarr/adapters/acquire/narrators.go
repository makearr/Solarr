package acquire

import (
	"context"
	"database/sql"
	"errors"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// WorkNarrators implements apiserver.WorkNarrators for audiobooks.
type WorkNarrators struct {
	Works    library.Works
	Series   library.Series
	Desired  library.Desired
	Registry *media.Registry
	Clock    clock.Clock
	// Recheck queues the cutoff check of one work, which decides whether another reading is still wanted.
	Recheck func(ctx context.Context, workID, categoryID int64) error
}

// readAloud answers a work's narrating module and library; ErrSeriesNotFound for a work nobody reads.
func (a WorkNarrators) readAloud(ctx context.Context, workID int64) (media.Narrating, int64, error) {
	mediaType, err := a.Works.MediaTypeOf(ctx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, apiserver.ErrSeriesNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	narrating, ok := media.Capability[media.Narrating](a.Registry, media.Key(mediaType))
	if !ok || !narrating.HasNarrators() {
		return nil, 0, apiserver.ErrSeriesNotFound
	}
	items, err := a.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil || len(items) == 0 {
		return narrating, 0, err
	}
	return narrating, items[0].CategoryID, nil
}

// Narrators implements apiserver.WorkNarrators.
func (a WorkNarrators) Narrators(ctx context.Context, workID int64) (gen.WorkNarrators, error) {
	out := gen.WorkNarrators{Preferred: []string{}, Held: []string{}}
	narrating, categoryID, err := a.readAloud(ctx, workID)
	if err != nil {
		return out, err
	}
	found, err := narrating.Narration(ctx, categoryID, workID)
	if err != nil {
		return out, err
	}
	out.Preferred, out.Held = append(out.Preferred, found.Preferred...), append(out.Held, found.Held...)
	out.Readings = make([]struct {
		Abridged   bool     `json:"abridged"`
		Asin       string   `json:"asin"`
		Language   string   `json:"language"`
		Narrators  []string `json:"narrators"`
		RuntimeMin int      `json:"runtime_min"`
		Synthetic  bool     `json:"synthetic"`
		Title      string   `json:"title"`
	}, len(found.Readings))
	for i, reading := range found.Readings {
		entry := &out.Readings[i]
		entry.Asin, entry.Title, entry.Language, entry.Narrators = reading.ID, reading.Title, reading.Language, append([]string{}, reading.Narrators...)
		entry.RuntimeMin, entry.Abridged, entry.Synthetic = reading.RuntimeMin, reading.Abridged, reading.Synthetic
	}
	return out, nil
}

// SetPreferred implements apiserver.WorkNarrators.
func (a WorkNarrators) SetPreferred(ctx context.Context, workID int64, preferred []string) error {
	_, categoryID, err := a.readAloud(ctx, workID)
	if err != nil {
		return err
	}
	if err := a.Series.SetPreferredNarrators(ctx, a.Clock.Now(), workID, preferred); err != nil {
		return err
	}
	if categoryID == 0 || a.Recheck == nil {
		return nil
	}
	return a.Recheck(ctx, workID, categoryID)
}
