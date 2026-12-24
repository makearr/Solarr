package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/anidb"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/metadata/bookbrainz"
	"github.com/makearr/Solarr/internal/metadata/fanart"
	"github.com/makearr/Solarr/internal/metadata/fantlab"
	"github.com/makearr/Solarr/internal/metadata/googlebooks"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/internetarchive"
	"github.com/makearr/Solarr/internal/metadata/itunes"
	"github.com/makearr/Solarr/internal/metadata/kitsu"
	"github.com/makearr/Solarr/internal/metadata/mdblist"
	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/metadata/myanimelist"
	"github.com/makearr/Solarr/internal/metadata/omdb"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/metadata/radarrmeta"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/metadata/theaudiodb"
	"github.com/makearr/Solarr/internal/metadata/theporndb"
	"github.com/makearr/Solarr/internal/metadata/thexem"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/metadata/whisparr"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// theAudioDBArtist is music.ArtistArt over TheAudioDB, asking nothing while it is switched off.
func (p *process) theAudioDBArtist(client theaudiodb.Client) music.ArtistArt {
	return func(ctx context.Context, artistMBID string) (string, string, error) {
		if !*p.cache.Snapshot().MetadataSettings().TheAudioDB {
			return "", "", nil
		}
		artist, err := client.Artist(ctx, artistMBID)
		if errors.Is(err, theaudiodb.ErrNotFound) {
			return "", "", nil
		}
		return artist.Photo, artist.Biography, err
	}
}

// tvService is the process's one TV service: Skyhook and TVmaze each on their own ADR-13 bucket, TVmaze at its
// published 20 calls per 10 seconds.
func (p *process) tvService() tv.Service {
	p.tvOnce.Do(func() {
		wall := clock.NewSystem()
		client := func(name string) *httpx.Client { return p.providerClient(name, nil, httpx.ClientConfig{}) }
		p.tmdbShared = tmdb.New(p.readThrough(providerTMDB, client(providerTMDB), metacache.ReadThroughConfig{
			IgnoredParams: []string{"api_key"}, Bypass: tmdb.IsConnectionTest,
		}), p.tmdbCredential, "").WithLanguage(p.metadataLanguage)
		p.tvdbShared = tvdb.New(p.readThrough(providerTVDB, client(providerTVDB), metacache.ReadThroughConfig{}), p.tvdbKey, nil, wall.Now)
		p.anilistShared = anilist.New(client(providerAniList))
		p.skyhookShared, p.tvmazeShared = skyhook.New(client(providerSkyhook)), tvmaze.New(client(providerTVmaze))
		p.xemShared = thexem.New(client(providerTheXEM), metacache.New(p.metadata).Counting(&p.metadataLookups), wall)
		p.tvShared = tv.Service{
			Skyhook: p.skyhookShared, TVmaze: p.tvmazeShared, TMDB: p.tmdbShared, AniList: p.anilistShared, Wikidata: p.wikidataFacts(),
			Local: p.localMetadata(), Records: p.tvRecords, AnimeIDs: p.animeIDs(),
			Kitsu:  kitsu.New(p.providerClient(providerKitsu, nil, httpx.ClientConfig{})),
			MAL:    myanimelist.New(p.providerClient(providerMAL, nil, httpx.ClientConfig{}), p.providerKey(settings.TVSourceMAL)),
			AniDB:  anidb.New(p.providerClient(providerAniDB, nil, httpx.ClientConfig{AnswerFailed: anidb.AnswerFailed}), p.providerKey(settings.TVSourceAniDB)),
			IMDb:   p.imdbData(),
			OMDb:   omdb.New(p.providerClient(providerOMDb, nil, httpx.ClientConfig{}), p.providerKey(settings.MovieSourceOMDb)),
			Fanart: fanart.New(p.providerClient(providerFanart, nil, httpx.ClientConfig{}), p.providerKey(settings.MovieSourceFanart)),
			Scene:  sceneSource{client: p.xemShared, enabled: func() bool { return p.cache.Snapshot().ProviderEnabled(settings.SourceTheXEM) }},
			Priority: func() []string {
				return p.cache.Snapshot().MetadataSourcesFor(settings.Category{MediaType: tv.MediaType})
			},
			PriorityFor: func(categoryID int64) []string {
				snapshot := p.cache.Snapshot()
				category, found := snapshot.Category(categoryID)
				if !found {
					return nil
				}
				return snapshot.MetadataSourcesFor(category)
			},
			Patience: jobs.NewPatience(jobs.NewItemRetries(p.jobs), clock.NewSystem()),
			AltTitleLanguages: func(categoryID int64) []string {
				snapshot := p.cache.Snapshot()
				category, found := snapshot.Category(categoryID)
				if !found || category.LanguageProfileID == nil {
					return nil
				}
				profile, found := snapshot.LanguageProfile(*category.LanguageProfileID)
				if !found {
					return nil
				}
				languages := append(slices.Clone(profile.AudioRequired), profile.AudioPreferred...)
				slices.Sort(languages)
				return slices.Compact(languages)
			},
			Grace:     p.availabilityGrace,
			Orderings: p.tvdbShared, MetadataLanguage: p.metadataLanguage,
			MonitorNewSeasons: func(categoryID int64) bool {
				category, _ := p.cache.Snapshot().Category(categoryID)
				return settings.GetCategory(category, tv.MonitorNewSeasonsKey)
			},
			KindOf: func(categoryID int64) string {
				category, _ := p.cache.Snapshot().Category(categoryID)
				return category.Kind
			},
			DefaultType: func(categoryID int64) tv.SeriesType {
				category, _ := p.cache.Snapshot().Category(categoryID)
				return tv.SeriesType(settings.GetCategory(category, settings.SeriesDefaultTypeKey))
			},
			Series: library.NewSeries(p.library), Exclusions: library.NewExclusions(p.library), Reader: library.NewSeriesReader(p.library), Desired: library.NewDesired(p.library), Clock: wall, Logger: p.logger,
		}
	})
	return p.tvShared
}

// movieService is the process's one movie service: TMDB on the bucket TV already uses, Radarr's keyless service behind it.
func (p *process) movieService() movie.Service {
	p.movieOnce.Do(func() {
		p.tvService()
		proxy := radarrmeta.New(p.providerClient(providerRadarrMeta, nil, httpx.ClientConfig{}))
		p.movieShared = movie.Service{
			Wikidata: p.wikidataFacts(), Records: p.movieRecords,
			MDBList: mdblist.New(p.providerClient(providerMDBList, nil, httpx.ClientConfig{}), p.providerKey(settings.MovieSourceMDBList)),
			OMDb:    omdb.New(p.providerClient(providerOMDb, nil, httpx.ClientConfig{}), p.providerKey(settings.MovieSourceOMDb)),
			IMDb:    p.imdbData(),
			Fanart:  fanart.New(p.providerClient(providerFanart, nil, httpx.ClientConfig{}), p.providerKey(settings.MovieSourceFanart)),
			TVDB:    p.tvdbShared,
			Local:   p.localMetadata(),
			Priority: func() []string {
				return p.cache.Snapshot().MetadataSourcesFor(settings.Category{MediaType: movie.MediaType})
			},
			PriorityFor: func(categoryID int64) []string {
				snapshot := p.cache.Snapshot()
				category, found := snapshot.Category(categoryID)
				if !found {
					return nil
				}
				return snapshot.MetadataSourcesFor(category)
			},
			TMDB: p.tmdbShared, Proxy: proxy,
			Series: library.NewSeries(p.library), Reader: library.NewSeriesReader(p.library), Desired: library.NewDesired(p.library),
			Franchises: library.NewFranchises(p.library), Exclusions: library.NewExclusions(p.library), Clock: clock.NewSystem(), Logger: p.logger,
		}
	})
	return p.movieShared
}

// bookService is the process's one book service of a format: Open Library, Google Books and Audible on buckets books
// and audiobooks share, steered by the one Wikidata cache.
func (p *process) bookService(format book.Format) book.Service {
	p.bookOnce.Do(func() {
		openLibrary := openlibrary.New(p.providerClient(providerOpenLibrary, nil, httpx.ClientConfig{}))
		googleBooks := googlebooks.New(p.providerClient(providerGoogleBooks, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceGoogleBooks))
		audibleClient := p.providerClient(providerAudible, nil, httpx.ClientConfig{})
		catalog := audible.New(audibleClient, audibleClient, nil)
		appleBooks := itunes.New(p.providerClient(providerITunes, nil, httpx.ClientConfig{}))
		fantLab := fantlab.New(p.providerClient(providerFantLab, nil, httpx.ClientConfig{}))
		musicBrainz := p.musicBrainzProvider()
		bookBrainz := bookbrainz.New(p.providerClient(providerBookBrainz, nil, httpx.ClientConfig{}))
		hardcoverClient := hardcover.New(p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceHardcover))
		shows := &book.ShowCache{Now: clock.NewSystem().Now, Source: podcast.New(p.providerClient(providerITunes, nil, httpx.ClientConfig{}), p.providerClient(providerPodcastFeeds, nil, httpx.ClientConfig{}))}
		p.bookShared = map[string]book.Service{}
		for _, each := range book.Formats {
			p.bookShared[each.MediaType] = book.Service{
				Format: each, OpenLibrary: openLibrary, GoogleBooks: googleBooks, Audible: catalog, ITunes: appleBooks, FantLab: fantLab, BookBrainz: bookBrainz, MusicBrainz: musicBrainz, MusicBrainzOn: func() bool { return p.cache.Snapshot().ProviderEnabled(settings.SourceMusicBrainz) }, Hardcover: hardcoverClient, Archive: internetarchive.New(p.providerClient(providerInternetArchive, nil, httpx.ClientConfig{})), Wikidata: p.wikidataFacts(), Local: p.localMetadata(), Records: p.bookRecords, Shows: shows,
				PriorityFor: func(categoryID int64) []string {
					snapshot := p.cache.Snapshot()
					category, found := snapshot.Category(categoryID)
					if !found {
						return nil
					}
					return snapshot.MetadataSourcesFor(category)
				},
				Series: library.NewSeries(p.library), Reader: library.NewSeriesReader(p.library), Desired: library.NewDesired(p.library),
				Franchises: library.NewFranchises(p.library), Identity: library.NewIdentity(p.library), Translations: &book.TranslationFolds{Format: each, Identity: library.NewIdentity(p.library), Source: openLibrary, Editions: hardcover.New(p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceHardcover)), Languages: func() []string { return p.bookLanguages(0) }, Patience: jobs.NewPatience(jobs.NewItemRetries(p.jobs), clock.NewSystem()), Logger: p.logger}, Exclusions: library.NewExclusions(p.library), Clock: clock.NewSystem(), Logger: p.logger,
			}
		}
	})
	return p.bookShared[format.MediaType]
}

// bookCatalog is a book type's screens' data source.
func (p *process) bookCatalog(format book.Format) book.Catalog {
	return book.Catalog{
		Service: p.bookService(format), Categories: settingsview.Categories{Cache: p.cache}, DefaultProfileID: p.defaultQualityProfileID,
		AllowAgain: func(ctx context.Context, provider, externalID string) error {
			return workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)}.Allow(ctx, format.MediaType, provider, externalID)
		},
	}
}

// movieCatalog is the movie screens' data source.
func (p *process) movieCatalog() movie.Catalog {
	return movie.Catalog{
		Service: p.movieService(), Categories: settingsview.Categories{Cache: p.cache}, DefaultProfileID: p.defaultQualityProfileID,
		FranchiseStore: library.NewFranchises(p.library),
		AllowAgain: func(ctx context.Context, provider, externalID string) error {
			return workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)}.Allow(ctx, movie.MediaType, provider, externalID)
		},
	}
}

// seriesCatalog is the TV screens' data source.
func (p *process) seriesCatalog() adapters.SeriesCatalog {
	return adapters.SeriesCatalog{
		Service: p.tvService(), Reader: library.NewSeriesReader(p.library), Desired: library.NewDesired(p.library),
		Categories: settingsview.Categories{Cache: p.cache}, DefaultProfileID: p.defaultQualityProfileID, Clock: clock.NewSystem(),
		Remover: p.fileRemover(), AfterAdd: p.lookForCrossoverPartsAgain,
	}
}

// lookForCrossoverPartsAgain has the next franchise pass compare every family of series once more and runs one at once.
func (p *process) lookForCrossoverPartsAgain(ctx context.Context) {
	if err := library.NewCrossovers(p.library).ForgetFamilyChecks(ctx); err != nil {
		p.logger.Warn("crossover families not reset", "error", err)
		return
	}
	if _, err := p.enqueueFranchisePass(ctx); err != nil {
		p.logger.Warn("franchise pass not queued", "error", err)
	}
}

// tvProviders is apiserver.TVProviders over the process's four TV sources.
func (p *process) tvProviders() workcatalog.TVProviders {
	p.tvService()
	snapshot := func() *settings.Snapshot { return p.cache.Snapshot() }
	return workcatalog.TVProviders{Probes: []workcatalog.TVProviderProbe{
		{
			Info: apiserver.TVProviderInfo{ID: "skyhook", Name: "Skyhook (Sonarr's TheTVDB proxy)", Key: "not_needed",
				Adds: "Series, episodes in TheTVDB's aired order, cast and artwork. The numbering basis."},
			Ping: func(ctx context.Context) error { _, err := p.skyhookShared.Search(ctx, "test"); return err },
		},
		{
			Info: apiserver.TVProviderInfo{ID: "tvmaze", Name: "TVmaze", Key: "not_needed",
				Adds: "Air times with the network's time zone, aliases and web channels."},
			Ping: func(ctx context.Context) error { _, err := p.tvmazeShared.Show(ctx, 1); return err },
		},
		{
			Info: apiserver.TVProviderInfo{ID: "tmdb", Name: "TMDB", Key: "missing",
				Adds: "Cast, crew and guest stars, artwork, keywords, networks and alternative titles. Needs your own free key."},
			Keyed: func() string {
				if snapshot().TMDBConfigured() {
					return "stored"
				}
				return "missing"
			},
			Ping: func(ctx context.Context) error {
				err := p.tmdbShared.Ping(ctx)
				if errors.Is(err, tmdb.ErrBadKey) {
					return errors.New("TMDB refused the key")
				}
				return err
			},
		},
		{
			Info: apiserver.TVProviderInfo{ID: "anilist", Name: "AniList", Key: "not_needed",
				Adds: "The titles anime is released under (romaji, English, native, synonyms) and banners; only for anime."},
			Ping: func(ctx context.Context) error { return p.anilistShared.Ping(ctx) },
		},
		{
			Info: apiserver.TVProviderInfo{ID: "tvdb", Name: "TheTVDB", Key: "built_in",
				Adds: "Direct access to TheTVDB: every ordering (DVD, absolute), characters and artwork."},
			Keyed: func() string {
				if snapshot().TVDBConfigured() {
					return "stored"
				}
				return "built_in"
			},
			Ping: func(ctx context.Context) error { return p.tvdbShared.Ping(ctx) },
		},
		{
			Info: apiserver.TVProviderInfo{ID: "thexem", Name: "TheXEM", Key: "not_needed",
				Adds: "Scene numbering: searches ask for the numbers releases carry (S02E05 where TheTVDB says S01E25) and either is accepted."},
			Ping: func(ctx context.Context) error { return p.xemShared.Ping(ctx) },
		},
	}}
}

// sceneSource is TheXEM, mapping nothing while it is switched off (the next refresh then drops the scene numbers).
type sceneSource struct {
	client  thexem.Client
	enabled func() bool
}

func (s sceneSource) Mappings(ctx context.Context, tvdbID int64) ([]thexem.Mapping, error) {
	if !s.enabled() {
		return nil, nil
	}
	return s.client.Mappings(ctx, tvdbID)
}

func (s sceneSource) Names(ctx context.Context, tvdbID int64) ([]string, error) {
	if !s.enabled() {
		return nil, nil
	}
	return s.client.Names(ctx, tvdbID)
}

// unidentifiedTV places queued TV files by a person's choice.
func (p *process) unidentifiedTV() adapters.UnidentifiedTV {
	queue := library.NewUnidentified(p.library)
	return adapters.UnidentifiedTV{
		Identifier: tv.Identifier{
			Service: p.tvService(), Unidentified: queue, Clock: clock.NewSystem(), DefaultProfileID: p.defaultQualityProfileID,
			Categories: settingsview.Categories{Cache: p.cache}, Enrich: p.enrichAfterAdd("tv"),
		},
		Unidentified: queue, Exclusions: workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)},
	}
}

// adultService is the process's one adult service: Whisparr's server and the three stash-box servers, each on a bucket of
// its own, in each library's order.
func (p *process) adultService() adult.Service {
	p.adultOnce.Do(func() {
		server := func(provider, endpoint string) adult.Server {
			config := httpx.ClientConfig{AnswerFailed: stashbox.AnswerFailed}
			return stashbox.New(p.providerClient(provider, nil, config), endpoint, p.providerKey(provider)).
				WithFingerprintBucket(p.providerClient(provider+providerFingerprintSuffix, nil, config))
		}
		p.adultShared = adult.Service{
			Memo:     adult.NewSearchMemo(clock.NewSystem()),
			Local:    p.localMetadata(),
			Records:  p.adultRecords,
			Whisparr: whisparr.New(p.providerClient(providerWhisparr, nil, httpx.ClientConfig{Timeout: whisparrTimeout})),
			Movies:   theporndb.New(p.providerClient(providerThePornDB, nil, httpx.ClientConfig{}), p.providerKey(settings.AdultSourceThePornDB)),
			Servers: map[string]adult.Server{
				adult.ProviderStashDB:   server(providerStashDB, stashbox.StashDBEndpoint),
				adult.ProviderThePornDB: server(providerThePornDB, stashbox.ThePornDBEndpoint),
				adult.ProviderFansDB:    server(providerFansDB, stashbox.FansDBEndpoint),
			},
			Sources: settings.DefaultAdultSources,
			PriorityFor: func(categoryID int64) []string {
				snapshot := p.cache.Snapshot()
				category, found := snapshot.Category(categoryID)
				if !found {
					return nil
				}
				return snapshot.MetadataSourcesFor(category)
			},
			Series: library.NewSeries(p.library), Reader: library.NewSeriesReader(p.library), Desired: library.NewDesired(p.library),
			Exclusions: library.NewExclusions(p.library), Clock: clock.NewSystem(), Logger: p.logger,
		}
	})
	return p.adultShared
}

// adultCatalog is the adult screens' data source.
func (p *process) adultCatalog() adult.Catalog {
	return adult.Catalog{
		Performers: &adult.PerformerAdds{People: library.NewPeople(p.library), Now: func() time.Time { return clock.NewSystem().Now() }},
		Studios:    &adult.StudioAdds{Organisations: library.NewOrganisations(p.library), Follows: library.NewSubscriptions(p.library), Now: func() time.Time { return clock.NewSystem().Now() }},
		Service:    p.adultService(), Categories: settingsview.Categories{Cache: p.cache}, DefaultProfileID: p.defaultQualityProfileID,
		AllowAgain: func(ctx context.Context, provider, externalID string) error {
			return workcatalog.WorkExclusions{Exclusions: library.NewExclusions(p.library)}.Allow(ctx, adult.MediaType, provider, externalID)
		},
	}
}

// typeServices are the per-type services, each built once so every caller shares its providers' rate buckets (ADR-13).
type typeServices struct {
	tvOnce   sync.Once
	tvShared tv.Service
	// movieOnce builds the movie providers once, on the same TMDB bucket as TV.
	movieOnce   sync.Once
	movieShared movie.Service
	// bookOnce builds the book providers once, books and audiobooks sharing their buckets; bookShared by media type.
	bookOnce   sync.Once
	bookShared map[string]book.Service
	// adultOnce builds the adult providers once; adultShared is the one service over them.
	adultOnce   sync.Once
	adultShared adult.Service
}
