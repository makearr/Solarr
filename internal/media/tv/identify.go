package tv

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ErrNoEpisodes means a queued file's name does not say which episode it is and the person did not either.
var ErrNoEpisodes = media.Refusal("tv: the file's name does not say which episode it is; give the season and episode")

// ErrEpisodeUnknown means the series has no episode the file was said to be.
var ErrEpisodeUnknown = media.Refusal("tv: the series has no such episode")

// Identifier places a queued file by a person's decision: the series they chose and, when the name does not say, the
// season and episodes.
type Identifier struct {
	Service Service
	// Enrich asks a created series' slow providers afterwards; nil asks none.
	Enrich           func(ctx context.Context, workID int64)
	Unidentified     library.Unidentified
	Clock            clock.Clock
	DefaultProfileID int64
	Categories       interface {
		Category(id int64) (settings.Category, bool)
		ProfileFor(category settings.Category, fallback int64) int64
	}
}

// Resolve adds the series when the library does not hold it yet (an explicit choice lifts an exclusion), attaches the
// file to its episodes and takes it out of the queue for good. The episodes are the ones given, else those the file's
// own name states.
func (i Identifier) Resolve(ctx context.Context, categoryID int64, entry library.Row, ids IDs, season int, episodes []int) (int64, error) {
	keys := make([]library.PartKey, 0, len(episodes))
	for _, number := range episodes {
		keys = append(keys, library.PartKey{MediaRef: MediaRef(season, number)})
	}
	named := len(keys) == 0
	var info parsetv.Info
	if named {
		var ok bool
		info, ok = parsetv.ParsePath(entry.RelPath, i.Clock.Now())
		if keys = partKeys(info); !ok || len(keys) == 0 {
			return 0, ErrNoEpisodes
		}
	}
	workID, err := i.series(ctx, categoryID, ids)
	if err != nil {
		return 0, err
	}
	// Episodes a person gave stand; the ones the name states give way to the title it carries, as in a scan.
	if named {
		look := secondLook{reader: i.Service.Reader, categoryID: categoryID, workID: workID, now: i.Clock.Now()}
		numbers := newNumbering(look.series(ctx).Episodes, look.now)
		numbers.scene = sceneNumbers{}
		read, rivals := numbers.read(info, entry.RelPath, 0)
		unit := bareUnitOf(look.series(ctx), []string{entry.RelPath}, nil, "", look.now)
		if reading, others, applies := numbers.bare(unit, info, entry.RelPath); applies {
			if len(others) == 0 && len(reading) == 0 {
				return 0, ErrNoEpisodes
			}
			read, rivals = refKeys(reading), others
		}
		keys = look.byTitleOverNumber(ctx, entry.RelPath, read)
		if rivals != nil && slices.Equal(keys, read) {
			rejection := numbers.ambiguity(rivals)
			return 0, fmt.Errorf("%w: %s or %s", ErrNoEpisodes, rejection.Wanted, rejection.Got)
		}
	}
	// Asked first: a file is not to be left attached to the episodes that exist while the answer is an error.
	if _, missing, err := i.Service.Series.ResolveParts(ctx, workID, keys); err != nil {
		return 0, err
	} else if missing > 0 {
		return 0, ErrEpisodeUnknown
	}
	result, err := i.Service.Series.AttachFiles(ctx, i.Clock.Now(), workID, entry.RootFolderID, []library.SeriesFileLink{
		{MediaObjectID: entry.MediaObjectID, Parts: keys, KeepMonitoring: keepsMonitoring(i.Categories, categoryID)},
	})
	if err != nil {
		return 0, err
	}
	if len(result.Unresolved) > 0 {
		return 0, ErrEpisodeUnknown
	}
	if err := i.Unidentified.RecordManual(ctx, entry.MediaObjectID, workID, i.Clock.Now().Unix()); err != nil {
		return 0, err
	}
	if err := i.Unidentified.Clear(ctx, []int64{entry.MediaObjectID}); err != nil {
		return 0, err
	}
	return workID, nil
}

// series finds the work the ids name, or adds it with the library's own monitoring for a series a scan finds.
func (i Identifier) series(ctx context.Context, categoryID int64, ids IDs) (int64, error) {
	return findOrAddSeries(ctx, i.Service, i.Categories, i.DefaultProfileID, categoryID, ids, i.Enrich)
}

// findOrAddSeries is the work the ids name: the one held, else added as a series a scan would have found.
func findOrAddSeries(
	ctx context.Context, service Service, categories interface {
		Category(id int64) (settings.Category, bool)
		ProfileFor(category settings.Category, fallback int64) int64
	}, defaultProfileID, categoryID int64, ids IDs, enrich func(ctx context.Context, workID int64),
) (int64, error) {
	provider, external := ProviderTVDB, ids.TVDB
	if external == 0 {
		provider, external = ProviderTMDB, ids.TMDB
	}
	if id, held, err := service.Series.WorkByProviderID(ctx, MediaType, provider, strconv.FormatInt(external, 10)); err != nil {
		return 0, err
	} else if held {
		return id, nil
	}
	profile := defaultProfileID
	monitor := MonitorExisting
	if category, found := categories.Category(categoryID); found {
		profile = categories.ProfileFor(category, profile)
		monitor = scanMonitor(category.TVMonitor)
	}
	switch batch.AskedMonitor(ctx) {
	case batch.MonitorNone:
		monitor = MonitorNone
	case batch.MonitorAll:
		monitor = MonitorAll
	case batch.MonitorFuture:
		monitor = MonitorFuture
	case string(MonitorMissing), string(MonitorExisting), string(MonitorRecent), string(MonitorPilot), string(MonitorFirstSeason), string(MonitorLastSeason):
		monitor = MonitorOption(batch.AskedMonitor(ctx))
	}
	workID, _, err := media.AddFast(ctx, enrich, func(ctx context.Context) (int64, bool, error) {
		added, err := service.Add(ctx, AddRequest{IDs: ids, CategoryID: categoryID, ProfileID: profile, Monitor: monitor})
		return added.WorkID, added.Created, err
	})
	if err != nil {
		return 0, fmt.Errorf("tv: add the chosen series: %w", err)
	}
	return workID, nil
}
