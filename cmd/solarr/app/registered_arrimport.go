package app

import (
	"context"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// arrImporters is each *Arr app's mapping onto its media type.
func (p *process) arrImporters() map[settings.ArrApp]arrmap.Importer {
	wall := clock.NewSystem()
	monitors := arrmap.Monitors{
		Series: library.NewSeries(p.library), Desired: library.NewDesired(p.library), People: library.NewPeople(p.library),
		Subscriptions: library.NewSubscriptions(p.library), Organisations: library.NewOrganisations(p.library), Registry: p.media, Clock: wall,
	}
	categories := settingsview.Categories{Cache: p.cache}
	profileFor := func(category settings.Category) int64 {
		return categories.ProfileFor(category, p.defaultQualityProfileID)
	}
	warm := func(what string, fact wikidata.FactKind) func(context.Context, []string) {
		return arrmap.LogWarm(p.logger, wall, what, func(ctx context.Context, ids []string) error { return p.wikidataFacts().Warm(ctx, fact, ids) })
	}
	return map[settings.ArrApp]arrmap.Importer{
		settings.ArrAppLidarr: music.LidarrImport{
			Categories: categories, Identity: library.NewIdentity(p.library), People: library.NewPeople(p.library), Desired: library.NewDesired(p.library),
			Monitors: monitors, DefaultProfileID: p.defaultQualityProfileID, Clock: wall,
			Filters: library.NewReleaseFilters(p.library), Tags: library.NewPeople(p.library), Logger: p.logger,
		},
		settings.ArrAppSonarr: tv.SonarrImport{
			Adder: p.tvService(), Cache: p.cache, Desired: library.NewDesired(p.library), ProfileFor: profileFor,
			Warm: warm("series", wikidata.FactSeries), Monitors: monitors, Tags: library.NewPeople(p.library), Filters: library.NewReleaseFilters(p.library), Logger: p.logger,
		},
		settings.ArrAppRadarr: movie.RadarrImport{
			Adding: p.movieCatalog(), Cache: p.cache, ProfileFor: profileFor, Warm: warm("films", wikidata.FactFilm), Monitors: monitors, Persons: p.tmdbShared,
		},
		settings.ArrAppWhisparr: adult.WhisparrImport{
			Adding: p.adultCatalog(), Organisations: library.NewOrganisations(p.library), Monitors: monitors,
		},
		settings.ArrAppReadarr: book.ReadarrImport{
			Adding: map[string]media.Adding{book.Ebook.MediaType: p.bookCatalog(book.Ebook), book.Audiobook.MediaType: p.bookCatalog(book.Audiobook)},
			Cache:  p.cache, Monitors: monitors,
		},
		settings.ArrAppChaptarr: book.ReadarrImport{
			Adding: map[string]media.Adding{book.Ebook.MediaType: p.bookCatalog(book.Ebook), book.Audiobook.MediaType: p.bookCatalog(book.Audiobook)},
			Cache:  p.cache, Monitors: monitors,
		},
		settings.ArrAppKapowarr: comic.ManagerImport{App: settings.ArrAppKapowarr, Adding: p.comicCatalog(), Monitors: monitors},
		settings.ArrAppMylar:    comic.ManagerImport{App: settings.ArrAppMylar, Adding: p.comicCatalog(), Monitors: monitors},
		settings.ArrAppComicarr: comic.ManagerImport{App: settings.ArrAppComicarr, Adding: p.comicCatalog(), Monitors: monitors},
	}
}

// wantedVideos is the video works the Wanted list includes: those of the libraries that switched music videos on.
func (p *process) wantedVideos() library.WantedVideos {
	return music.WantedVideosOf(p.cache.Snapshot())
}
