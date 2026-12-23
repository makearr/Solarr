package app

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/cmd/solarr/adapters/acquire"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// tvIndexerConns is indexerConns for TV: the same connections, searched in TV's categories with tvsearch's parameters.
func (p *process) tvIndexerConns(ctx context.Context) ([]judge.Conn, error) {
	return p.searchConns(ctx, indexer.RootTV, nil, "tvsearch", "tv-search")
}

// movieIndexerConns is indexerConns for movies: the same connections, searched in the movie categories with the
// movie function's parameters.
func (p *process) movieIndexerConns(ctx context.Context) ([]judge.Conn, error) {
	return p.searchConns(ctx, indexer.RootMovies, nil, "movie", "movie-search")
}

// bookIndexerConns is indexerConns for a book type: the same connections, searched in its Newznab categories with the
// book function's parameters.
func (p *process) bookIndexerConns(format book.Format) func(ctx context.Context) ([]judge.Conn, error) {
	return func(ctx context.Context) ([]judge.Conn, error) {
		return p.searchConns(ctx, indexer.RootBooks, slices.Clone(format.FeedCategories), "book", "book-search")
	}
}

// comicIndexerConns is indexerConns for comics: the same connections, searched in Newznab's comic and book categories by text.
func (p *process) comicIndexerConns(ctx context.Context) ([]judge.Conn, error) {
	return p.searchConns(ctx, indexer.RootBooks, slices.Clone(comic.FeedCategories), "search", "search")
}

// adultIndexerConns is indexerConns for the adult type: the same connections, searched in Newznab's XXX categories by text.
func (p *process) adultIndexerConns(ctx context.Context) ([]judge.Conn, error) {
	return p.searchConns(ctx, indexer.RootAdult, slices.Clone(adult.FeedCategories), "search", "search")
}

// tvGrab builds the TV module's automatic search over the real stores.
func (p *process) tvGrab() tv.Grab {
	return tv.Grab{Search: p.tvSearch(), Dispatch: p.dispatchOf(tv.MediaType)}
}

// tvSearch is the TV module's search over the real stores; what is already downloading is not asked for again.
func (p *process) tvSearch() tv.Search {
	blocklist, sightings, filters := library.NewBlocklistStore(p.library), library.NewSightings(p.library), library.NewReleaseFilters(p.library)
	return tv.Search{
		Series:     library.NewSeriesReader(p.library),
		Broadcasts: library.NewCrossovers(p.library).SameContentOf,
		InFlight: func(ctx context.Context, itemID int64) (map[string]bool, error) {
			parts, _, err := library.NewAcquisitions(p.library).InFlightParts(ctx, itemID)
			return parts, err
		},
		Deps: works.Deps{Desired: library.NewDesired(p.library), Candidates: statistics.NewCandidates(p.statistics), Settings: p.cache, Clock: clock.NewSystem(), Blocklist: &blocklist, Sightings: &sightings, ReleaseFilters: &filters},
	}
}

// dispatchOf is dispatchFor with what a media type adds: a TV season names the episodes a release holds, so several
// downloads of it may run together.
func (p *process) dispatchOf(mediaType string) dispatch.Dispatch {
	dispatch := p.dispatchFor(mediaType)
	if mediaType == tv.MediaType {
		dispatch.PartsOf = p.tvSearch().ReleaseParts
	}
	return dispatch
}

// musicSearch builds internal/media/music.Search over the real stores.
func (p *process) musicSearch() music.Search {
	blocklist, sightings := library.NewBlocklistStore(p.library), library.NewSightings(p.library)
	filters := library.NewReleaseFilters(p.library)
	return music.Search{
		Works: library.NewWorks(p.library), Desired: library.NewDesired(p.library),
		Candidates: statistics.NewCandidates(p.statistics), Settings: p.cache, Clock: clock.NewSystem(),
		Blocklist: &blocklist, Sightings: &sightings, VideoReader: library.NewSeriesReader(p.library), ReleaseFilters: &filters,
	}
}

// musicGrab is Lidarr's automatic search: search, then send the best release.
func (p *process) musicGrab() music.Grab {
	return music.Grab{Search: p.musicSearch(), Dispatch: p.musicDispatch()}
}

// musicDispatch builds internal/media/dispatch.Dispatch (ADR-57's own
// acquire.send) over the real stores.
func (p *process) musicDispatch() dispatch.Dispatch { return p.dispatchFor(string(music.MediaType)) }

// searchCategoryJob is the per-category candidate search (todo 5.2).
func (p *process) searchCategoryJob() media.JobRegistration {
	return media.JobRegistration{Definition: music.SearchCategoryDefinition, Handler: music.NewSearchCategoryJob(music.SearchCategoryConfig{
		Grab: p.musicGrab(), Indexers: p.indexerConns, Clock: clock.NewSystem(), Logger: p.logger,
	})}
}

// candidateSearcher builds acquire.CandidateSearch over the real stores.
func (p *process) candidateSearcher() acquire.CandidateSearch {
	return acquire.CandidateSearch{
		Works: library.NewWorks(p.library), Desired: library.NewDesired(p.library), Searching: workcatalog.MediaTypes{Registry: p.media}.SearchingOf,
		Recognising: workcatalog.MediaTypes{Registry: p.media}.RecognisingOf,
		Candidates:  statistics.NewCandidates(p.statistics), Settings: p.cache, Blocklist: p.blocklistStore(),
		Dispatch: p.musicDispatch(), DispatchFor: p.dispatchOf, Clock: clock.NewSystem(),
		EnqueueCategory: func(ctx context.Context, categoryID int64) (jobs.EnqueueResult, error) {
			return music.EnqueueSearchCategory(ctx, p.queue, jobs.PriorityInteractive, categoryID)
		},
		EnqueueItems: func(ctx context.Context, categoryID int64, itemIDs []int64) (jobs.EnqueueResult, error) {
			return music.EnqueueSearchItems(ctx, p.queue, jobs.PriorityInteractive, categoryID, itemIDs)
		},
		EnqueueCutoffUnmet: func(ctx context.Context, categoryID int64) (jobs.EnqueueResult, error) {
			return music.EnqueueSearchCutoffUnmet(ctx, p.queue, jobs.PriorityInteractive, categoryID)
		},
		SearchesStopped: func() bool { return p.solarrMode().SearchesStopped() },
	}
}

// tvBroadcastSeries maps each series to the others that air the same broadcasts, from the same-broadcast links.
func (p *process) tvBroadcastSeries(ctx context.Context) (map[int64][]int64, error) {
	pairs, err := library.NewCrossovers(p.library).Pairs(ctx, tv.MediaType)
	if err != nil {
		return nil, err
	}
	linked := map[int64][]int64{}
	for _, pair := range pairs {
		if !slices.Contains(linked[pair.WorkID], pair.OtherWorkID) {
			linked[pair.WorkID] = append(linked[pair.WorkID], pair.OtherWorkID)
		}
	}
	return linked, nil
}
