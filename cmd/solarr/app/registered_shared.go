package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// This file holds what several media types are wired with alike.

// searchAndSend is a type's automatic search of one wanted item.
type searchAndSend func(ctx context.Context, itemID int64, conns []judge.Conn, origin dispatch.GrabOrigin, now time.Time) (works.GrabResult, error)

// huntWith searches one item the hunt chose and sends the best release.
func (p *process) huntWith(
	conns func(ctx context.Context) ([]judge.Conn, error), search searchAndSend, notSearchable error,
) func(ctx context.Context, itemID int64) (plan.Outcome, error) {
	return func(ctx context.Context, itemID int64) (plan.Outcome, error) {
		found, err := conns(ctx)
		if err != nil {
			return plan.OutcomeSearched, err
		}
		result, err := search(ctx, itemID, found, dispatch.GrabAutomatic, clock.NewSystem().Now())
		switch {
		case errors.Is(err, notSearchable):
			return plan.OutcomeNotWanted, nil
		case err != nil:
			return plan.OutcomeSearched, err
		case result.AlreadyInFlight || result.PeerWait:
			return plan.OutcomeInFlight, nil
		case result.Search.Answered == 0:
			return plan.OutcomeNoAnswer, nil
		}
		if result.Sent != nil || result.Held {
			p.logger.Info("hunt: release chosen", slog.Int64("item_id", itemID), slog.Bool("held", result.Held))
		}
		return plan.OutcomeSearched, nil
	}
}

// refreshAtOnce reads one work again in its own library without a job: it is one work and a few requests.
func (p *process) refreshAtOnce(
	mediaType string, refresh func(ctx context.Context, libraryID, workID int64) error,
) func(ctx context.Context, workID int64) (bool, error) {
	return func(ctx context.Context, workID int64) (bool, error) {
		libraries, err := p.workLibraries(ctx, workID)
		if err != nil {
			return false, err
		}
		if len(libraries) == 0 {
			return false, fmt.Errorf("%s %d is in no library", mediaType, workID)
		}
		return false, refresh(ctx, libraries[0], workID)
	}
}

// searchDeps are the stores every type's search reads.
func (p *process) searchDeps() works.Deps {
	blocklist, sightings, filters := library.NewBlocklistStore(p.library), library.NewSightings(p.library), library.NewReleaseFilters(p.library)
	return works.Deps{
		Desired: library.NewDesired(p.library), Candidates: statistics.NewCandidates(p.statistics), Settings: p.cache, Clock: clock.NewSystem(),
		Blocklist: &blocklist, Sightings: &sightings, ReleaseFilters: &filters,
	}
}

// automaticDispatch sends what a type's automatic search chose, while a root of the library has room.
func (p *process) automaticDispatch(mediaType string) dispatch.Automatic {
	return dispatch.Automatic{
		Dispatch: p.dispatchFor(mediaType), Name: mediaType,
		FreeSpace: func(categoryID int64) (int64, bool) { return p.cache.Snapshot().AcquisitionHeadroom(categoryID) },
	}
}

func (p *process) libraries() []settings.Category { return p.cache.Snapshot().Categories() }

func (p *process) rootFoldersOf(categoryID int64) []settings.RootFolder {
	return p.cache.Snapshot().RootFoldersForCategory(categoryID)
}

// metadataSourcesOf is the order a library asks its metadata sources in; none for a library that is gone.
func (p *process) metadataSourcesOf(categoryID int64) []string {
	snapshot := p.cache.Snapshot()
	category, found := snapshot.Category(categoryID)
	if !found {
		return nil
	}
	return snapshot.MetadataSourcesFor(category)
}

// allowAgain lets a work a person excluded be added again.
func (p *process) allowAgain(mediaType string) func(ctx context.Context, provider, externalID string) error {
	return func(ctx context.Context, provider, externalID string) error {
		return workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)}.Allow(ctx, mediaType, provider, externalID)
	}
}

// importPlacer puts an import's files into its library.
func (p *process) importPlacer(identity library.Identity) placer.Placer {
	return placer.New(placer.Config{
		FS: p.fsys, Roots: settingsview.DrainRoots{Cache: p.cache}, Affinity: p.cache, Identity: identity,
		Blocked: library.NewBlockedContentStore(p.library), Clock: clock.NewSystem(), Logger: p.logger,
		TransferLadder: p.transferLadder, GroupID: lookupGroupID, SubtitlePolicy: p.subtitlePolicy,
	})
}

func (p *process) hardcoverClient() hardcover.Client {
	return hardcover.New(p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceHardcover))
}
