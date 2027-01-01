package app

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"sync"

	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// readCertificationAges reads the age of each certification stored before ages were, with its media type's reading;
// a failure is logged, never fatal: those works count as unrated until their next refresh.
func (p *process) readCertificationAges(ctx context.Context) {
	read, err := library.NewPeople(p.library).BackfillCertificationAges(ctx, func(mediaType, rating string) int64 {
		if reader, ok := media.Capability[media.Rating](p.media, media.Key(mediaType)); ok {
			if age, known := reader.RatingAge(rating); known {
				return age
			}
		}
		return -1
	})
	if err != nil {
		p.logger.Warn("certification ages not read", slog.Any("error", err))
	}
	if read > 0 {
		p.logger.Info("certification ages read", slog.Int("certifications", read))
	}
}

// ratingAdmits says whether a library's maximum rating lets in a work admitting age (-1 unrated).
func (p *process) ratingAdmits(categoryID, age int64) bool {
	category, found := p.cache.Snapshot().Category(categoryID)
	return !found || category.AdmitsAge(age)
}

// ratingLimit is a library's maximum rating; false when it has none.
func (p *process) ratingLimit(categoryID int64) (library.RatingLimit, bool) {
	category, found := p.cache.Snapshot().Category(categoryID)
	if !found || category.MaxAge == nil {
		return library.RatingLimit{}, false
	}
	return library.RatingLimit{MaxAge: *category.MaxAge, AllowUnrated: category.AllowUnrated}, true
}

// suggester names the library a work belongs in by the libraries' rules (plan 10-libraries L5).
func (p *process) suggester() workcatalog.Suggester {
	// One screening importer per suggester: each new one reads every held studio again.
	screener := sync.OnceValue(p.adultImporter)
	return workcatalog.Suggester{
		Registry: p.media, Settings: p.cache, People: library.NewPeople(p.library), Works: library.NewWorks(p.library),
		Identity: library.NewIdentity(p.library), Unidentified: library.NewUnidentified(p.library), FitFile: p.fitFile(),
		ScreenType: p.screenType(), ScreenPath: func(ctx context.Context, relPath string, identified bool) string {
			return screener().ScreenPath(ctx, relPath, identified)
		},
		Paths: library.NewHeldNames(p.library).WorkPathsIn,
		Now:   func() int64 { return clock.NewSystem().Now().Unix() },
	}
}

func (p *process) checkStore() workcatalog.CheckStore {
	return workcatalog.CheckStore{Results: library.NewCheckResults(p.library), Works: library.NewWorks(p.library), Settings: p.cache}
}

// pinProfilesOfLibrariesWithoutAList runs once: items added under another profile than their library's default keep
// judging by it as a visible override, since the stored profile id is no longer read (QUAL-6).
func (p *process) pinProfilesOfLibrariesWithoutAList(ctx context.Context) {
	const repair = "pin-stored-quality-profiles"
	if p.cache.Snapshot().OneOffDone(repair) {
		return
	}
	desired := library.NewDesired(p.library)
	snapshot := p.cache.Snapshot()
	for _, category := range snapshot.Categories() {
		if len(category.QualityProfileIDs) > 0 {
			continue
		}
		defaultID := judge.DefaultProfileID(snapshot, category)
		if defaultID == 0 {
			defaultID = p.defaultQualityProfileID
		}
		pinned, err := desired.PinOffDefaultProfiles(ctx, category.ID, defaultID)
		if err != nil {
			p.logger.Warn("stored quality profiles not pinned", slog.Any("error", err))
			return
		}
		if pinned > 0 {
			p.logger.Info("items keep the quality profile they were added with", slog.Int64("library", category.ID), slog.Int64("items", pinned))
		}
	}
	if err := p.cache.MarkOneOffDone(ctx, clock.NewSystem(), repair); err != nil {
		p.logger.Warn("quality profile pinning not recorded", slog.Any("error", err))
	}
}

// forgetRecordsOfRemovedLists runs once: the TMDB chart lists Discover took over were deleted by a settings migration, which
// cannot reach the records library.db keeps for them.
func (p *process) forgetRecordsOfRemovedLists(ctx context.Context) {
	const repair = "forget-records-of-folded-chart-lists"
	if p.cache.Snapshot().OneOffDone(repair) {
		return
	}
	records := library.NewImportLists(p.library)
	ids, err := records.ListIDs(ctx)
	if err != nil {
		p.logger.Warn("import list records not listed", slog.Any("error", err))
		return
	}
	for _, id := range ids {
		if _, err := p.cache.ImportList(ctx, id); !errors.Is(err, settings.ErrNotFound) {
			if err != nil {
				p.logger.Warn("import list not read", slog.Int64("list_id", id), slog.Any("error", err))
				return
			}
			continue
		}
		if err := records.Forget(ctx, id); err != nil {
			p.logger.Warn("import list records not dropped", slog.Int64("list_id", id), slog.Any("error", err))
			return
		}
	}
	if err := p.cache.MarkOneOffDone(ctx, clock.NewSystem(), repair); err != nil {
		p.logger.Warn("import list cleanup not recorded", slog.Any("error", err))
	}
}

// certificationAge is the age a certification text means in a library, -1 when it is empty or unreadable.
func (p *process) certificationAge(categoryID int64, certification string) int64 {
	category, found := p.cache.Snapshot().Category(categoryID)
	if !found {
		return -1
	}
	if reader, ok := media.Capability[media.Rating](p.media, media.Key(category.MediaType)); ok {
		if age, known := reader.RatingAge(certification); known {
			return age
		}
	}
	return -1
}

// fitFile is how well a lone file suits each media type, asked of the importers the Best match import routes by.
func (p *process) fitFile() func(mediaType, relPath string) float64 {
	importers := p.batchImporters()
	return func(mediaType, relPath string) float64 {
		fitter, ok := importers[mediaType].(batch.Fitter)
		if !ok {
			return 0
		}
		unit := inspect.Unit{Directory: path.Dir(relPath), Media: []inspect.File{{RelPath: relPath, SizeBytes: 1 << 30, Class: inspect.ClassMedia}}}
		return fitter.Fit(unit)
	}
}

// mediaTypeOf is a library's media type, empty for one that is gone.
func (p *process) mediaTypeOf(categoryID int64) string {
	category, found := p.cache.Snapshot().Category(categoryID)
	if !found {
		return ""
	}
	return category.MediaType
}
