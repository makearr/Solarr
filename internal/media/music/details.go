package music

import (
	"context"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Details reads the year and form of an album held without them; the zero value reads nothing.
type Details struct {
	Albums interface {
		Album(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID, releaseMBID string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error)
	}
	Identity detailStore
	Clock    clock.Clock
}

type detailStore interface {
	WorkExternalID(ctx context.Context, workID int64, provider string) (string, bool, error)
	RefineWork(ctx context.Context, at, workID int64, workYear *int64, workReleaseDate, workPrimaryType string) error
	SetSecondaryTypes(ctx context.Context, workID int64, source string, types []string) error
}

// ReadDetails implements media.Detailing from the release group; an album of a catalogue alone was written with all
// its source states when it was added.
func (m Module) ReadDetails(ctx context.Context, workID int64) error {
	d := m.Details
	if d.Albums == nil {
		return nil
	}
	id, ok, err := d.Identity.WorkExternalID(ctx, workID, ProviderReleaseGroup)
	if err != nil || !ok {
		return err
	}
	group, _, err := d.Albums.Album(ctx, musicbrainz.PriorityEnrich, id, "")
	if errors.Is(err, musicbrainz.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("music: details of work %d: %w", workID, err)
	}
	year, date, primary, _, _ := refinementFor(group, musicbrainz.Release{})
	if err := d.Identity.RefineWork(ctx, d.Clock.Now().Unix(), workID, year, date, primary); err != nil {
		return fmt.Errorf("music: details of work %d: %w", workID, err)
	}
	return d.Identity.SetSecondaryTypes(ctx, workID, "musicbrainz", group.SecondaryTypes)
}
