package tv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/mediaserver"
	"github.com/makearr/Solarr/internal/metadata/anidb"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/fanart"
	"github.com/makearr/Solarr/internal/metadata/imdbdata"
	"github.com/makearr/Solarr/internal/metadata/kitsu"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
	"github.com/makearr/Solarr/internal/metadata/myanimelist"
	"github.com/makearr/Solarr/internal/metadata/omdb"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/language"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// ErrNoSource means neither provider could say anything about the series.
var ErrNoSource = errors.New("tv: no provider knows this series")

// SeriesSource is the Skyhook client as the service needs it.
type SeriesSource interface {
	Series(ctx context.Context, tvdbID int64) (skyhook.Series, error)
	Search(ctx context.Context, term string) ([]skyhook.Series, error)
}

// ShowSource is the TVmaze client as the service needs it.
type ShowSource interface {
	Show(ctx context.Context, id int64) (tvmaze.Show, error)
	LookupTVDB(ctx context.Context, tvdbID int64) (tvmaze.Show, error)
	Episodes(ctx context.Context, id int64) ([]tvmaze.Episode, error)
	Aliases(ctx context.Context, id int64) ([]string, error)
	Cast(ctx context.Context, id int64) ([]tvmaze.CastMember, error)
}

// RichSource is the TMDB client as the service needs it.
type RichSource interface {
	Configured() bool
	Series(ctx context.Context, id int64) (tmdb.Series, error)
	Seasons(ctx context.Context, seriesID int64, numbers []int) (map[int]tmdb.Season, error)
	SeasonIn(ctx context.Context, seriesID int64, number int, language string) (tmdb.Season, error)
	FindByTVDB(ctx context.Context, tvdbID int64) (tmdb.Hit, error)
	FindByIMDb(ctx context.Context, imdbID string) (tmdb.Hit, error)
	Search(ctx context.Context, term string, year int) ([]tmdb.Hit, error)
	SeriesTitles(ctx context.Context, id int64) ([]string, error)
}

// AnimeSource is the AniList client as the service needs it.
type AnimeSource interface {
	Media(ctx context.Context, id int64) (anilist.Media, error)
}

// RatingSource is the OMDb client as the service needs it.
type RatingSource interface {
	Configured() bool
	Movie(ctx context.Context, imdb string) (omdb.Movie, error)
	Season(ctx context.Context, imdb string, number int) (omdb.Season, error)
}

// AnimeEntrySource is the Kitsu client as the service needs it.
type AnimeEntrySource interface {
	ByAniList(ctx context.Context, anilistID int64) (kitsu.Anime, error)
}

// PictureSource is the fanart.tv client as the service needs it.
type PictureSource interface {
	Configured() bool
	Show(ctx context.Context, tvdb int64) (fanart.Show, error)
}

// maxAnimeEntries bounds how many of an anime's cours are asked of AniList, which splits one series into several entries.
const maxAnimeEntries = 5

// maxTMDBOnlyHits is how many search slots shows only TMDB lists may take, so Skyhook's long answer cannot hide them.
const maxTMDBOnlyHits = 5

// maxCreditSeasons bounds the per-season calls guest stars and episode crew cost.
const maxCreditSeasons = 40

// Service reads series from the providers and stores them.
type Service struct {
	Skyhook SeriesSource
	TVmaze  ShowSource
	// TMDB is nil or unconfigured until the user gives a key; TV then works on the other two.
	TMDB RichSource
	// AniList adds the titles anime is released under; nil skips it.
	AniList AnimeSource
	// OMDb adds the IMDb rating and the English plot, Fanart the clear logos and banners; nil skips either.
	OMDb RatingSource
	// IMDb is IMDb's downloaded ratings dataset; nil, or never downloaded, answers none.
	IMDb DatasetRatings
	// Kitsu adds an anime's synopsis, rating and the ids of the other anime sites; nil skips it.
	Kitsu AnimeEntrySource
	// MAL and AniDB add an anime's score by the ids Kitsu or AniList named; nil skips either.
	MAL   AnimeScoreSource
	AniDB AnimeRegistrySource
	// Local asks the media servers the library takes metadata from; nil asks none.
	Local  mediaserver.LocalAsker
	Fanart PictureSource
	// AnimeIDs gives the anime registry ids of a TheTVDB series (AniDB, MyAnimeList, AniList) from an id map; nil asks none.
	AnimeIDs func(ctx context.Context, tvdb int64) (anidb, mal, anilist []int64)
	// AnimeEntries says where each anime registry entry of a TheTVDB series sits in it; nil asks none.
	AnimeEntries func(ctx context.Context, tvdb int64) []AnimeEntryPlace
	// Records answers the definition-file provider of a key, nil for one that is not (or no longer) active.
	Records func(key string) RecordProvider
	// Priority is the configured TV source order, read per fetch; nil is the default order.
	Priority func() []string
	// PriorityFor is a library's own order; nil, or an empty answer, follows Priority.
	PriorityFor func(categoryID int64) []string
	// Grace is the configured wait after an episode's time, read per write; nil leaves each part its default.
	Grace func() library.AvailabilityGrace
	// MonitorNewSeasons says whether a library monitors the seasons a refresh finds; nil follows the series.
	MonitorNewSeasons func(categoryID int64) bool
	// AltTitleLanguages are the languages a library's language profile asks for, whose episode titles are stored beside the
	// primary ones; nil stores none.
	AltTitleLanguages func(categoryID int64) []string
	// Patience is optional: a season title TMDB did not answer is left alone for a day, then a week, then a month.
	Patience *jobs.Patience
	// KindOf answers a library's kind; nil takes none.
	KindOf func(categoryID int64) string
	// DefaultType answers a library's own default series type; nil or "" follows its kind.
	DefaultType func(categoryID int64) SeriesType
	// Orderings lists a series in TheTVDB's other orderings (DVD, absolute, ...); nil offers the aired one only.
	Orderings OrderingSource
	// MetadataLanguage is the language episode titles are wanted in, a two-letter code; nil or empty asks no translation.
	MetadataLanguage func() string
	// Wikidata gives the ids its item records, steering the other providers to the right entry; nil asks none.
	Wikidata IDBridge
	// Scene is TheXEM, the numbers scene releases carry where they differ from TheTVDB's; nil maps none.
	Scene  SceneSource
	Series library.Series
	// Exclusions are the works the user removed and asked not to see again.
	Exclusions library.Exclusions
	Reader     library.SeriesReader
	Desired    library.Desired
	Clock      clock.Clock
	Logger     *slog.Logger
}

// Fetch merges every source that knows the series (ADR-8): Skyhook sets identity and numbering, TMDB adds credits and
// artwork, TVmaze air times. A failing source is skipped; only all failing is an error.
func (s Service) Fetch(ctx context.Context, ids IDs) (Series, error) {
	return s.FetchFor(ctx, 0, ids)
}

// EpisodeList is a series with its episodes, from the sources that list them and no other: credits, scores and pictures
// cost dozens of requests a series. TMDB is asked only for a series TheTVDB does not have.
func (s Service) EpisodeList(ctx context.Context, ids IDs) (Series, error) {
	ids = s.completeIDs(ctx, ids)
	order := []string{settings.TVSourceSkyhook, settings.TVSourceTVmaze}
	if ids.TVDB == 0 {
		order = []string{settings.TVSourceTMDB}
	}
	return s.fetch(ctx, 0, ids, false, order)
}

// FetchFor is Fetch in the order of a library, which also decides the media servers asked.
func (s Service) FetchFor(ctx context.Context, categoryID int64, ids IDs) (Series, error) {
	return s.fetch(ctx, categoryID, ids, false, media.FastAddOrder(ctx, s.order(categoryID)))
}

// order is the providers a library asks, best first: its own, else the instance's.
func (s Service) order(categoryID int64) []string {
	if s.PriorityFor != nil && categoryID != 0 {
		if order := s.PriorityFor(categoryID); len(order) > 0 {
			return order
		}
	}
	if s.Priority != nil {
		if order := s.Priority(); len(order) > 0 {
			return order
		}
	}
	return settings.DefaultTVSources
}

// fetch is Fetch; recentOnly asks TMDB for the guest stars of the newest seasons only, which is all a refresh needs.
func (s Service) fetch(ctx context.Context, categoryID int64, ids IDs, recentOnly bool, order []string) (Series, error) {
	ids = s.withAnimeIDs(ctx, s.completeIDs(ctx, s.bridgeIDs(ctx, ids, order)))
	var sources []Series
	var failed []string
	bySource := map[string]Series{}
	if ids.TVDB > 0 && s.Skyhook != nil && slices.Contains(order, settings.TVSourceSkyhook) {
		series, err := s.Skyhook.Series(ctx, ids.TVDB)
		if err != nil {
			s.warn("skyhook", ids.TVDB, err)
			if metaresolve.Outage(err, skyhook.ErrNotFound) {
				failed = append(failed, sourceSkyhook)
			}
		} else {
			sources = append(sources, FromSkyhook(series))
			bySource[settings.TVSourceSkyhook] = sources[len(sources)-1]
			if ids.TVmaze == 0 {
				ids.TVmaze = series.TVMazeID
			}
			if ids.TMDB == 0 {
				ids.TMDB = series.TMDBID
			}
			if ids.IMDb == "" {
				ids.IMDb = series.IMDbID
			}
			if len(ids.AniList) == 0 {
				ids.AniList = series.AniListIDs
			}
		}
	}
	// The three remaining sources each have their own rate bucket, so they are asked at the same time; the order
	// they are merged in stays TMDB, AniList, TVmaze.
	type fetched struct {
		series Series
		found  bool
		// failed is the source answering an error that is not "no such series".
		failed bool
	}
	var rich Series
	haveRich := false
	var wrongTVmaze atomic.Int64
	asked := slices.DeleteFunc([]string{settings.TVSourceTMDB, settings.TVSourceAniList, settings.TVSourceTVmaze, settings.TVSourceKitsu, settings.TVSourceMAL, settings.TVSourceAniDB, settings.MovieSourceIMDb, settings.TVSourceOMDb, settings.TVSourceFanart}, func(source string) bool { return !slices.Contains(order, source) })
	for _, source := range order {
		if strings.HasPrefix(source, settings.LocalSourcePrefix) || s.recordProvider(source) != nil {
			asked = append(asked, source)
		}
	}
	answers := metaresolve.AskAll(ctx, asked,
		func(ctx context.Context, source string) (fetched, error) {
			switch source {
			case settings.TVSourceTMDB:
				series, found, failed := s.fetchTMDB(ctx, ids, recentOnly)
				return fetched{series: series, found: found, failed: failed}, nil
			case settings.TVSourceAniList:
				series, found, failed := s.fetchAniList(ctx, ids)
				return fetched{series: series, found: found, failed: failed}, nil
			case settings.TVSourceKitsu:
				series, found, failed := s.fetchKitsu(ctx, ids)
				return fetched{series: series, found: found, failed: failed}, nil
			case settings.TVSourceMAL:
				series, found, failed := s.fetchMAL(ctx, ids)
				return fetched{series: series, found: found, failed: failed}, nil
			case settings.TVSourceAniDB:
				series, found, failed := s.fetchAniDB(ctx, ids)
				return fetched{series: series, found: found, failed: failed}, nil
			case settings.MovieSourceIMDb:
				series, found, failed := s.fetchIMDb(ctx, ids)
				return fetched{series: series, found: found, failed: failed}, nil
			case settings.TVSourceOMDb:
				series, found, failed := s.fetchOMDb(ctx, ids, recentOnly)
				return fetched{series: series, found: found, failed: failed}, nil
			case settings.TVSourceFanart:
				series, found, failed := s.fetchFanart(ctx, ids)
				return fetched{series: series, found: found, failed: failed}, nil
			}
			if strings.HasPrefix(source, settings.LocalSourcePrefix) {
				series, found := s.fetchLocal(ctx, categoryID, source, ids)
				return fetched{series: series, found: found}, nil
			}
			if s.recordProvider(source) != nil {
				series, found := s.askRecord(ctx, source, ids)
				return fetched{series: series, found: found}, nil
			}
			if s.TVmaze == nil {
				return fetched{}, nil
			}
			show, found, rejected, failed := s.findShow(ctx, ids)
			if rejected > 0 {
				wrongTVmaze.Store(rejected)
			}
			if !found {
				return fetched{failed: failed}, nil
			}
			series, failed := s.fromShow(ctx, show)
			return fetched{series: series, found: true, failed: failed}, nil
		})
	for _, answer := range answers {
		if answer.Err != nil {
			s.warn(answer.Source, ids.TVDB, answer.Err)
		}
		if answer.Value.failed {
			failed = append(failed, answer.Source)
		}
		if !answer.Value.found {
			continue
		}
		sources = append(sources, answer.Value.series)
		bySource[answer.Source] = answer.Value.series
		if answer.Source == settings.TVSourceTMDB {
			rich, haveRich = answer.Value.series, true
		}
	}
	facts, haveFacts := s.wikidataFacts(ctx, ids, order)
	if haveFacts && facts.Summary != "" {
		sources = append(sources, Series{IDs: IDs{Wikidata: facts.QID}, Overview: facts.Summary, Sources: []string{settings.SourceWikidata}})
		bySource[settings.SourceWikidata] = sources[len(sources)-1]
	}
	if len(sources) == 0 && len(failed) > 0 {
		return Series{}, fmt.Errorf("%w: %w", ErrNoSource, media.ErrSourceUnavailable)
	}
	if len(sources) == 0 {
		return Series{}, ErrNoSource
	}
	merged := Merge(inOrder(sources, bySource, order)...)
	if wrong := wrongTVmaze.Load(); wrong > 0 && merged.IDs.TVmaze == wrong {
		merged.IDs.TVmaze = bySource[settings.TVSourceTVmaze].IDs.TVmaze
	}
	// Ids the series was asked by (a folder name, a file) are kept even when no source of the order repeats them.
	mergeIDs(&merged.IDs, IDs{TVDB: ids.TVDB, TMDB: ids.TMDB, IMDb: ids.IMDb, Wikidata: ids.Wikidata, AniDB: ids.AniDB, MAL: ids.MAL, AniList: ids.AniList})
	merged.Failed = failed
	if len(merged.NumberingDisagrees) > 0 && s.Logger != nil {
		s.Logger.Info("sources number seasons differently; air times are matched by date", slog.Any("seasons", merged.NumberingDisagrees))
	}
	merged.Type = DetectType(merged)
	if merged.AirTime != nil && merged.AirTime.Timezone == "" {
		if zone := GuessZone(merged.OriginalCountry); zone != "" {
			merged.AirTime.Timezone, merged.AirTime.Guessed = zone, true
		}
	}
	if haveRich {
		if len(merged.Episodes) == 0 && len(rich.TMDBEpisodes) > 0 {
			merged.Episodes, merged.Basis = rich.TMDBEpisodes, ProviderTMDB+":default"
		}
		merged.Credits = guardEpisodeCredits(merged.Credits, merged.Episodes)
	}
	ApplyPriority(&merged, bySource, order)
	s.fillTitlesFromTVDB(ctx, &merged, ids.TVDB)
	s.translateSeriesFromTVDB(ctx, &merged, ids.TVDB)
	s.translateTitlesFromTVDB(ctx, &merged, ids.TVDB)
	// Wikidata's genres are too fine ("crime drama television series") to lead; they only fill where no one has any.
	if len(merged.Genres) == 0 && haveFacts {
		merged.Genres = facts.Genres
	}
	return merged, nil
}

// wikidataFacts is what Wikidata and the English Wikipedia article say of the series, when the library asks Wikidata.
func (s Service) wikidataFacts(ctx context.Context, ids IDs, order []string) (wikidata.WorkFacts, bool) {
	if s.Wikidata == nil || ids.TVDB == 0 || !slices.Contains(order, settings.SourceWikidata) {
		return wikidata.WorkFacts{}, false
	}
	id := strconv.FormatInt(ids.TVDB, 10)
	facts, err := s.Wikidata.FactsOf(ctx, wikidata.FactSeries, []string{id})
	if err != nil {
		s.warn("wikidata", ids.TVDB, err)
		return wikidata.WorkFacts{}, false
	}
	found, known := facts[id]
	return found, known
}

// AnimeScoreSource is the MyAnimeList client as the service needs it.
type AnimeScoreSource interface {
	Configured() bool
	Anime(ctx context.Context, id int64) (myanimelist.Anime, error)
}

// AnimeRegistrySource is the AniDB client as the service needs it.
type AnimeRegistrySource interface {
	Configured() bool
	Anime(ctx context.Context, id int64) (anidb.Anime, error)
}

// fetchMAL reads the score and synopsis of the anime's first MyAnimeList id.
func (s Service) fetchMAL(ctx context.Context, ids IDs) (Series, bool, bool) {
	if s.MAL == nil || !s.MAL.Configured() || len(ids.MAL) == 0 {
		return Series{}, false, false
	}
	anime, err := s.MAL.Anime(ctx, ids.MAL[0])
	if err != nil {
		return Series{}, false, s.askFailed("myanimelist", ids.TVDB, err, myanimelist.ErrNotFound)
	}
	return FromMAL(anime), true, false
}

// fetchAniDB reads the rating and description of the anime's first AniDB id.
func (s Service) fetchAniDB(ctx context.Context, ids IDs) (Series, bool, bool) {
	if s.AniDB == nil || !s.AniDB.Configured() || len(ids.AniDB) == 0 {
		return Series{}, false, false
	}
	anime, err := s.AniDB.Anime(ctx, ids.AniDB[0])
	if err != nil {
		return Series{}, false, s.askFailed("anidb", ids.TVDB, err, anidb.ErrNotFound)
	}
	return FromAniDB(anime), true, false
}

// askFailed logs a source's error and says it is an outage: anything but the source not knowing the series.
func (s Service) askFailed(source string, id int64, err, notFound error) bool {
	if errors.Is(err, notFound) {
		return false
	}
	s.warn(source, id, err)
	return metaresolve.Outage(err, notFound)
}

// fetchKitsu asks Kitsu for the first AniList entry of an anime; a series AniList does not know is not asked.
func (s Service) fetchKitsu(ctx context.Context, ids IDs) (Series, bool, bool) {
	if s.Kitsu == nil || len(ids.AniList) == 0 {
		return Series{}, false, false
	}
	entry, err := s.Kitsu.ByAniList(ctx, ids.AniList[0])
	if err != nil {
		return Series{}, false, s.askFailed("kitsu", ids.TVDB, err, kitsu.ErrNotFound)
	}
	return FromKitsu(entry), true, false
}

// DatasetRatings is IMDb's ratings dataset as the service needs it.
type DatasetRatings interface {
	Rating(ctx context.Context, title string) (score float64, votes int64, err error)
}

// fetchIMDb reads the series' rating from IMDb's dataset by its IMDb id.
func (s Service) fetchIMDb(ctx context.Context, ids IDs) (Series, bool, bool) {
	if s.IMDb == nil || ids.IMDb == "" {
		return Series{}, false, false
	}
	score, votes, err := s.IMDb.Rating(ctx, ids.IMDb)
	if err != nil {
		return Series{}, false, s.askFailed("imdb", ids.TVDB, err, imdbdata.ErrNotFound)
	}
	return Series{Rating: score, RatingVotes: int(votes), Sources: []string{settings.MovieSourceIMDb}}, true, false
}

// fetchOMDb asks OMDb for the series by its IMDb id; a series without one, or a missing key, is not asked.
func (s Service) fetchOMDb(ctx context.Context, ids IDs, recentOnly bool) (Series, bool, bool) {
	if s.OMDb == nil || !s.OMDb.Configured() || ids.IMDb == "" {
		return Series{}, false, false
	}
	movie, err := s.OMDb.Movie(ctx, ids.IMDb)
	if err != nil {
		return Series{}, false, s.askFailed("omdb", ids.TVDB, err, omdb.ErrNotFound)
	}
	series := FromOMDb(movie)
	series.EpisodeRatings = s.omdbEpisodeRatings(ctx, ids, movie, recentOnly)
	return series, true, false
}

// maxRatedSeasons bounds the season requests of one refresh: OMDb's free key allows a thousand a day.
const maxRatedSeasons = 30

// omdbEpisodeRatings reads the seasons' listings, one request per season; recentOnly reads the newest two, the stored
// ratings of the others being kept. A season OMDb lacks is left unrated, any other failure (its daily limit) ends the reading.
func (s Service) omdbEpisodeRatings(ctx context.Context, ids IDs, movie omdb.Movie, recentOnly bool) map[Key]EpisodeRating {
	seasons, _ := strconv.Atoi(movie.Seasons)
	first := 1
	if recentOnly {
		first = max(1, seasons-1)
	}
	ratings := map[Key]EpisodeRating{}
	for number := first; number <= min(seasons, first+maxRatedSeasons-1); number++ {
		season, err := s.OMDb.Season(ctx, ids.IMDb, number)
		if errors.Is(err, omdb.ErrNotFound) {
			continue
		}
		if err != nil {
			s.warn("omdb", ids.TVDB, err)
			break
		}
		for _, episode := range season.Episodes {
			score, err := strconv.ParseFloat(episode.IMDbRating, 64)
			position, positionErr := strconv.Atoi(episode.Episode)
			if err != nil || positionErr != nil || score <= 0 || score > 10 {
				continue
			}
			ratings[Key{number, position}] = EpisodeRating{Score: score}
		}
	}
	return ratings
}

// fetchFanart asks fanart.tv for the series' pictures by its TheTVDB id.
func (s Service) fetchFanart(ctx context.Context, ids IDs) (Series, bool, bool) {
	if s.Fanart == nil || !s.Fanart.Configured() || ids.TVDB == 0 {
		return Series{}, false, false
	}
	show, err := s.Fanart.Show(ctx, ids.TVDB)
	if err != nil {
		return Series{}, false, s.askFailed("fanart", ids.TVDB, err, fanart.ErrNotFound)
	}
	return FromFanart(show), true, false
}

// fetchAniList asks AniList for each cour of an anime Skyhook knows by AniList id; a series with none is not asked.
func (s Service) fetchAniList(ctx context.Context, ids IDs) (Series, bool, bool) {
	if s.AniList == nil || len(ids.AniList) == 0 {
		return Series{}, false, false
	}
	failed := false
	var entries []anilist.Media
	for _, id := range ids.AniList[:min(len(ids.AniList), maxAnimeEntries)] {
		entry, err := s.AniList.Media(ctx, id)
		if err != nil {
			s.warn("anilist", id, err)
			failed = failed || metaresolve.Outage(err, anilist.ErrNotFound)
			continue
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return Series{}, false, failed
	}
	return FromAniList(entries), true, failed
}

// completeIDs finds TheTVDB's id from TMDB's when only that is known, so a series added from TMDB still gets Skyhook's
// episodes.
func (s Service) completeIDs(ctx context.Context, ids IDs) IDs {
	if ids.TVDB > 0 || ids.TMDB == 0 || s.TMDB == nil || !s.TMDB.Configured() {
		return ids
	}
	series, err := s.TMDB.Series(ctx, ids.TMDB)
	if err != nil {
		s.warn("tmdb", ids.TMDB, err)
		return ids
	}
	ids.TVDB = series.ExternalIDs.TVDB
	if ids.IMDb == "" {
		ids.IMDb = series.ExternalIDs.IMDb
	}
	return ids
}

// withAnimeIDs fills the registry ids a series lacks from the id map; ids a file or another source named are kept.
func (s Service) withAnimeIDs(ctx context.Context, ids IDs) IDs {
	if s.AnimeIDs == nil || ids.TVDB == 0 || (len(ids.AniDB) > 0 && len(ids.MAL) > 0 && len(ids.AniList) > 0) {
		return ids
	}
	anidb, mal, anilist := s.AnimeIDs(ctx, ids.TVDB)
	if len(ids.AniDB) == 0 {
		ids.AniDB = anidb
	}
	if len(ids.MAL) == 0 {
		ids.MAL = mal
	}
	if len(ids.AniList) == 0 {
		ids.AniList = anilist
	}
	return ids
}

// IDBridge is Wikidata as a fetch asks it: the ids its item records for a series, and what it says of it.
type IDBridge interface {
	SeriesIDs(ctx context.Context, known wikidata.WorkIDs) (wikidata.WorkIDs, bool, error)
	FactsOf(ctx context.Context, kind wikidata.FactKind, ids []string) (map[string]wikidata.WorkFacts, error)
}

// Warmer is Wikidata read in bulk ahead of the lookups that follow.
type Warmer interface {
	Warm(ctx context.Context, kind wikidata.FactKind, ids []string) error
}

// WarmWikidata reads at once what Wikidata says of every series about to be refreshed whose library asks it, so each
// refresh finds it kept instead of asking on its own.
func (s Service) WarmWikidata(ctx context.Context, due []library.RefreshCandidate) {
	warmer, bulk := s.Wikidata.(Warmer)
	if !bulk {
		return
	}
	var ids []string
	for _, candidate := range due {
		if !slices.Contains(s.order(candidate.CategoryID), settings.SourceWikidata) {
			continue
		}
		if provider, err := s.Reader.ProviderIDs(ctx, candidate.WorkID); err == nil && provider[ProviderTVDB] != "" {
			ids = append(ids, provider[ProviderTVDB])
		}
	}
	if err := warmer.Warm(ctx, wikidata.FactSeries, ids); err != nil {
		s.warn("wikidata", 0, err)
	}
}

// bridgeIDs fills in the ids Wikidata's item records and the series lacks; first in the library's order, Wikidata also
// replaces the ones it disagrees with. TheTVDB's id, which found the item, is never changed.
func (s Service) bridgeIDs(ctx context.Context, ids IDs, order []string) IDs {
	at := slices.Index(order, settings.SourceWikidata)
	if s.Wikidata == nil || at < 0 {
		return ids
	}
	found, ok, err := s.Wikidata.SeriesIDs(ctx, wikidata.WorkIDs{TVDB: ids.TVDB, TMDB: ids.TMDB, IMDb: ids.IMDb})
	if err != nil {
		s.warn("wikidata", ids.TVDB, err)
		return ids
	}
	if !ok {
		return ids
	}
	leads := at == 0
	pick := func(have, theirs int64) int64 {
		if theirs > 0 && (have == 0 || leads) {
			return theirs
		}
		return have
	}
	if ids.TVDB == 0 {
		ids.TVDB = found.TVDB
	}
	ids.TMDB, ids.TVmaze = pick(ids.TMDB, found.TMDB), pick(ids.TVmaze, found.TVmaze)
	if found.IMDb != "" && (ids.IMDb == "" || leads) {
		ids.IMDb = found.IMDb
	}
	if len(ids.AniList) == 0 {
		ids.AniList = found.AniList
	}
	ids.Wikidata = cmp.Or(ids.Wikidata, found.QID)
	return ids
}

// fetchTMDB asks TMDB for the series and every season's guest stars; TMDB's own id is found from TheTVDB's or IMDb's
// when Skyhook did not carry it.
func (s Service) fetchTMDB(ctx context.Context, ids IDs, recentOnly bool) (Series, bool, bool) {
	if s.TMDB == nil || !s.TMDB.Configured() {
		return Series{}, false, false
	}
	id, failed := ids.TMDB, false
	if id == 0 && ids.TVDB > 0 {
		hit, err := s.TMDB.FindByTVDB(ctx, ids.TVDB)
		id, failed = hit.ID, err != nil && s.askFailed("tmdb", ids.TVDB, err, tmdb.ErrNotFound)
	}
	if id == 0 && ids.IMDb != "" {
		hit, err := s.TMDB.FindByIMDb(ctx, ids.IMDb)
		id, failed = hit.ID, failed || err != nil && s.askFailed("tmdb", ids.TVDB, err, tmdb.ErrNotFound)
	}
	if id == 0 {
		return Series{}, false, failed
	}
	series, err := s.TMDB.Series(ctx, id)
	if err != nil {
		s.warn("tmdb", id, err)
		return Series{}, false, metaresolve.Outage(err, tmdb.ErrNotFound)
	}
	newest := 0
	for _, entry := range series.Seasons {
		newest = max(newest, entry.SeasonNumber)
	}
	var wanted []int
	for _, entry := range series.Seasons {
		if len(wanted) == maxCreditSeasons {
			break
		}
		if recentOnly && entry.SeasonNumber < newest-1 {
			continue
		}
		wanted = append(wanted, entry.SeasonNumber)
	}
	seasons := s.fetchSeasons(ctx, id, wanted)
	return FromTMDB(series, seasons, ""), true, false
}

// seasonWorkers is how many of a series' seasons are asked of TMDB at once; its bucket still paces the calls.
const seasonWorkers = 4

// fetchSeasons reads the seasons' guest stars and episode crew, many to one request, in the order asked; a season TMDB
// does not answer is skipped.
func (s Service) fetchSeasons(ctx context.Context, id int64, numbers []int) []tmdb.Season {
	answers, err := s.TMDB.Seasons(ctx, id, numbers)
	if err != nil {
		s.warn("tmdb season", id, err)
	}
	var seasons []tmdb.Season
	for _, number := range numbers {
		if season, found := answers[number]; found {
			seasons = append(seasons, season)
		}
	}
	return seasons
}

// addAltTitles gives each episode its TMDB title in the languages the library's profile asks for, one call per season
// and language; recentOnly asks the newest two seasons, which is all a refresh adds. A failed call only leaves titles out.
func (s Service) addAltTitles(ctx context.Context, series *Series, categoryID int64, recentOnly bool) {
	if s.AltTitleLanguages == nil || s.TMDB == nil || !s.TMDB.Configured() || series.IDs.TMDB == 0 {
		return
	}
	languages := s.AltTitleLanguages(categoryID)
	if len(languages) == 0 {
		return
	}
	newest := 0
	for _, episode := range series.Episodes {
		newest = max(newest, episode.Season)
	}
	var seasons []int
	seen := map[int]bool{}
	for _, episode := range series.Episodes {
		if seen[episode.Season] || (recentOnly && episode.Season < newest-1) {
			continue
		}
		seen[episode.Season] = true
		seasons = append(seasons, episode.Season)
		if len(seasons) == maxCreditSeasons {
			break
		}
	}
	index := make(map[Key]int, len(series.Episodes))
	for i, episode := range series.Episodes {
		index[Key{episode.Season, episode.Number}] = i
	}
	type ask struct {
		season   int
		language string
	}
	var asks []ask
	for _, season := range seasons {
		for _, language := range languages {
			asks = append(asks, ask{season, language})
		}
	}
	const scope = "tv.season_titles"
	itemOf := func(a ask) string { return fmt.Sprintf("%d:%d:%s", series.IDs.TMDB, a.season, a.language) }
	waiting, err := s.Patience.Waiting(ctx, scope)
	if err != nil {
		s.warn("tmdb season titles", series.IDs.TMDB, err)
	}
	var due []ask
	for _, one := range asks {
		if _, wait := waiting[itemOf(one)]; !wait {
			due = append(due, one)
		}
	}
	asks = due
	answers := make([]*tmdb.Season, len(asks))
	var failedNow, answered []string
	for at, err := range parallel.Do(ctx, len(asks), seasonWorkers, func(ctx context.Context, i int) error {
		answer, err := s.TMDB.SeasonIn(ctx, series.IDs.TMDB, asks[i].season, asks[i].language)
		if err == nil {
			answers[i] = &answer
		}
		return err
	}) {
		if err != nil {
			s.warn("tmdb season titles", series.IDs.TMDB, err)
			failedNow = append(failedNow, itemOf(asks[at]))
		} else {
			answered = append(answered, itemOf(asks[at]))
		}
	}
	if err := errors.Join(s.Patience.Failed(ctx, scope, failedNow), s.Patience.Succeeded(ctx, scope, answered)); err != nil {
		s.warn("tmdb season titles", series.IDs.TMDB, err)
	}
	for i, answer := range answers {
		if answer == nil {
			continue
		}
		for _, found := range answer.Episodes {
			at, held := index[Key{found.SeasonNumber, found.EpisodeNumber}]
			if !held || found.Name == "" {
				continue
			}
			episode := &series.Episodes[at]
			// The same slot under another basis is another episode: its air date must agree.
			if found.AirDate != "" && episode.AirDate != "" && found.AirDate != episode.AirDate {
				continue
			}
			if found.Name != episode.Title && !slices.Contains(episode.AltTitles, AltTitle{asks[i].language, found.Name}) {
				episode.AltTitles = append(episode.AltTitles, AltTitle{asks[i].language, found.Name})
			}
		}
	}
}

// guardEpisodeCredits drops an episode credit whose episode aired on another date under the numbering basis, or is
// missing: a guest star on the wrong episode is worse than none.
func guardEpisodeCredits(credits []Credit, episodes []Episode) []Credit {
	aired := make(map[Key]string, len(episodes))
	for _, episode := range episodes {
		aired[Key{episode.Season, episode.Number}] = episode.AirDate
	}
	kept := credits[:0:0]
	for _, credit := range credits {
		if credit.Season == 0 && credit.Episode == 0 {
			kept = append(kept, credit)
			continue
		}
		date, found := aired[Key{credit.Season, credit.Episode}]
		if found && (credit.EpisodeAirDate == "" || date == "" || credit.EpisodeAirDate == date) {
			kept = append(kept, credit)
		}
	}
	return kept
}

// findShow asks TVmaze for the series; an id another provider supplied is trusted only while the show's own TheTVDB and
// IMDb ids agree (Skyhook lists the 2013 "Sua and XavpaRov" as TVmaze's id for its 2022 sequel), else rejected is that id.
func (s Service) findShow(ctx context.Context, ids IDs) (show tvmaze.Show, found bool, rejected int64, failed bool) {
	var err error
	switch {
	case ids.TVmaze > 0:
		show, err = s.TVmaze.Show(ctx, ids.TVmaze)
		if errors.Is(err, tvmaze.ErrNotFound) || err == nil && contradicts(show, ids) {
			rejected = ids.TVmaze
			if ids.TVDB == 0 {
				return tvmaze.Show{}, false, rejected, false
			}
			show, err = s.TVmaze.LookupTVDB(ctx, ids.TVDB)
			// Found by its TheTVDB id the show is the series, whatever IMDb id TVmaze has for it.
			if err == nil && contradicts(show, IDs{TVDB: ids.TVDB}) {
				return tvmaze.Show{}, false, rejected, false
			}
		}
	case ids.TVDB > 0:
		show, err = s.TVmaze.LookupTVDB(ctx, ids.TVDB)
	default:
		return tvmaze.Show{}, false, 0, false
	}
	if err != nil {
		failed = metaresolve.Outage(err, tvmaze.ErrNotFound)
		if failed {
			s.warn("tvmaze", firstNonZero(ids.TVmaze, ids.TVDB), err)
		}
		return tvmaze.Show{}, false, rejected, failed
	}
	return show, true, rejected, false
}

// contradicts is a TVmaze show naming a TheTVDB or IMDb id other than the one the series is known by.
func contradicts(show tvmaze.Show, ids IDs) bool {
	if show.Externals.TheTVDB != nil && ids.TVDB > 0 && *show.Externals.TheTVDB != ids.TVDB {
		return true
	}
	return show.Externals.IMDb != "" && ids.IMDb != "" && show.Externals.IMDb != ids.IMDb
}

// fromShow reads the rest of a TVmaze show; failed says its episodes, which carry the air times, could not be had.
func (s Service) fromShow(ctx context.Context, show tvmaze.Show) (series Series, failed bool) {
	episodes, err := s.TVmaze.Episodes(ctx, show.ID)
	if err != nil {
		failed = s.askFailed("tvmaze episodes", show.ID, err, tvmaze.ErrNotFound)
	}
	aliases, err := s.TVmaze.Aliases(ctx, show.ID)
	if err != nil {
		s.warn("tvmaze aliases", show.ID, err)
	}
	// TMDB's cast is the richer one and TVmaze's bucket is the slowest, so its cast is asked only without a TMDB key.
	var cast []tvmaze.CastMember
	if s.TMDB == nil || !s.TMDB.Configured() {
		if cast, err = s.TVmaze.Cast(ctx, show.ID); err != nil {
			s.warn("tvmaze cast", show.ID, err)
		}
	}
	return FromTVmaze(show, episodes, aliases, cast), failed
}

func (s Service) warn(source string, id int64, err error) {
	if s.Logger != nil {
		s.Logger.Warn("tv metadata source failed", slog.String("source", source), slog.Int64("id", id), slog.Any("error", err))
	}
}

func firstNonZero(values ...int64) int64 {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}

// AddRequest is Sonarr's add dialog: where the series goes and what starts out wanted.
type AddRequest struct {
	IDs        IDs
	CategoryID int64
	ProfileID  int64
	Monitor    MonitorOption
	Specials   bool
	AddedBy    *int64
}

// AddResult reports what an add stored.
type AddResult struct {
	WorkID   int64
	Created  bool
	Episodes int
	Seasons  int
	// Pruned are the episodes a refresh removed because Skyhook no longer lists them (nothing held on to them).
	Pruned []string
	// Series is the merged record that was stored, for a caller that answers with it.
	Series Series
}

// Add stores a series and a SET item per season. Adding what the library already holds is not an error: the series
// is refreshed and its seasons left as they are (Invariant 71).
func (s Service) Add(ctx context.Context, request AddRequest) (AddResult, error) {
	if !request.Monitor.Valid() {
		return AddResult{}, fmt.Errorf("tv: unknown monitor option %q", request.Monitor)
	}
	series, err := s.fetch(ctx, request.CategoryID, request.IDs, false, s.order(request.CategoryID))
	if err != nil {
		return AddResult{}, err
	}
	s.addAltTitles(ctx, &series, request.CategoryID, false)
	s.addSceneNumbers(ctx, &series)
	s.addOrderNumbers(ctx, &series)
	now := s.Clock.Now()
	stored, err := s.Series.Upsert(ctx, now, ToWrite(series, WriteOptions{Monitor: request.Monitor, Specials: request.Specials, Now: now, Grace: s.grace()}))
	if err != nil {
		return AddResult{}, err
	}

	if kindType := s.kindType(request.CategoryID); stored.Created && series.Type == SeriesStandard && kindType != SeriesStandard {
		// The library says what the providers did not: an anime library's series is anime.
		if err := s.SetSeriesType(ctx, stored.WorkID, kindType); err != nil {
			return AddResult{}, err
		}
	}
	monitoring := newMonitors(request.Monitor, request.Specials, now, series.Episodes)
	seasons, err := s.ensureSeasons(ctx, stored, series, monitoring.wants, request.CategoryID, request.ProfileID, request.AddedBy)
	if err != nil {
		return AddResult{}, err
	}
	return AddResult{WorkID: stored.WorkID, Created: stored.Created, Episodes: len(series.Episodes), Seasons: seasons, Series: series}, nil
}

// ApplyMonitor re-applies one of Sonarr's monitor choices to a series the library holds: the episodes it wants become
// monitored and the rest unmonitored, and each season follows. "Existing" wants the episodes with a file and "Missing"
// those without, which only a held series can know.
func (s Service) ApplyMonitor(ctx context.Context, categoryID, workID int64, option MonitorOption, specials bool) error {
	if !option.Valid() {
		return fmt.Errorf("tv: unknown monitor option %q", option)
	}
	now := s.Clock.Now()
	detail, err := s.Reader.GetOf(ctx, MediaType, categoryID, workID, now)
	if err != nil {
		return err
	}
	episodes := make([]Episode, len(detail.Episodes))
	for i, held := range detail.Episodes {
		episodes[i] = Episode{Season: held.Season, Number: held.Number, AirDate: held.Date, Special: held.Season == 0}
		if held.AvailableAt > 0 {
			episodes[i].AirUTC = time.Unix(held.AvailableAt, 0).UTC()
		}
	}
	monitoring := newMonitors(option, specials, now, episodes)
	wanted := make(map[int64]bool, len(episodes))
	for i, held := range detail.Episodes {
		switch option {
		case MonitorExisting:
			wanted[held.PartID] = held.Present && (held.Season > 0 || specials)
		case MonitorMissing:
			wanted[held.PartID] = !held.Present && monitoring.wants(episodes[i])
		default:
			wanted[held.PartID] = monitoring.wants(episodes[i])
		}
	}
	return s.Desired.ApplyPartMonitoring(ctx, workID, wanted)
}

// SetEpisodeMonitoring sets the monitored flag of the episodes named by (season, number), leaving any it does not name
// as it is, and each season follows; a Sonarr import carries its own per-episode choices over this way.
func (s Service) SetEpisodeMonitoring(ctx context.Context, categoryID, workID int64, wanted map[Key]bool) error {
	detail, err := s.Reader.GetOf(ctx, MediaType, categoryID, workID, s.Clock.Now())
	if err != nil {
		return err
	}
	byPart := make(map[int64]bool, len(wanted))
	for _, held := range detail.Episodes {
		if on, named := wanted[Key{held.Season, held.Number}]; named {
			byPart[held.PartID] = on
		}
	}
	return s.Desired.ApplyPartMonitoring(ctx, workID, byPart)
}

// EpisodeParts is the part id of each episode the series holds, by season and number.
func (s Service) EpisodeParts(ctx context.Context, categoryID, workID int64) (map[Key]int64, error) {
	detail, err := s.Reader.GetOf(ctx, MediaType, categoryID, workID, s.Clock.Now())
	if err != nil {
		return nil, err
	}
	parts := make(map[Key]int64, len(detail.Episodes))
	for _, held := range detail.Episodes {
		parts[Key{held.Season, held.Number}] = held.PartID
	}
	return parts, nil
}

// SetSeriesType records the user's own choice of series type; an empty type returns to what the providers say.
func (s Service) SetSeriesType(ctx context.Context, workID int64, kind SeriesType) error {
	return s.Series.SetManualField(ctx, s.Clock.Now(), workID, "series_type", string(kind))
}

// SetProfile gives every season of a series the quality profile, or returns them to the library's when nil.
func (s Service) SetProfile(ctx context.Context, categoryID, workID int64, profileID *int64) error {
	detail, err := s.Reader.GetOf(ctx, MediaType, categoryID, workID, s.Clock.Now())
	if err != nil {
		return err
	}
	for _, season := range detail.Summary.Seasons {
		if err := s.Desired.SetProfileOverride(ctx, season.DesiredItemID, profileID); err != nil {
			return err
		}
	}
	return nil
}

// RefreshRequest names a series the library holds and the library it is in.
type RefreshRequest struct {
	WorkID     int64
	CategoryID int64
	ProfileID  int64
	// Force rewrites the series in full although the providers answered what is stored: a person asked for the refresh.
	Force bool
}

// Refresh re-reads a series the library holds. Monitoring is the user's: an episode that is new follows its season, a
// season that is new is monitored when the series already has a monitored one (Sonarr's "monitor new items: all"),
// and specials never are. Nothing existing changes and no part is removed.
func (s Service) Refresh(ctx context.Context, request RefreshRequest) (AddResult, error) {
	provider, err := s.Reader.ProviderIDs(ctx, request.WorkID)
	if err != nil {
		return AddResult{}, err
	}
	ids := IDs{IMDb: provider[ProviderIMDb]}
	ids.TVDB, _ = ParseID(provider[ProviderTVDB])
	ids.TVmaze, _ = ParseID(provider[ProviderTVmaze])
	ids.TMDB, _ = ParseID(provider[ProviderTMDB])
	series, err := s.fetch(ctx, request.CategoryID, ids, true, s.order(request.CategoryID))
	if err != nil {
		return AddResult{}, err
	}
	// Skyhook sets the aired numbering: a refresh built on the fallback's numbers would add parts under other numbers.
	if slices.Contains(series.Failed, sourceSkyhook) {
		return AddResult{}, fmt.Errorf("tv: refresh of work %d skipped, %s did not answer: %w", request.WorkID, sourceSkyhook, media.ErrSourceUnavailable)
	}
	// A source the stored record was built from that does not answer would drop what only it supplied.
	builtFrom, err := s.Reader.FieldSourcesOf(ctx, request.WorkID)
	if err != nil {
		return AddResult{}, err
	}
	for _, source := range series.Failed {
		if slices.Contains(builtFrom, source) {
			return AddResult{}, fmt.Errorf("tv: refresh of work %d skipped, %s did not answer: %w", request.WorkID, source, media.ErrSourceUnavailable)
		}
	}
	s.addAltTitles(ctx, &series, request.CategoryID, true)
	manual, err := s.Reader.ManualFields(ctx, request.WorkID)
	if err != nil {
		return AddResult{}, err
	}
	applyAirTimeZone(&series, manual[FieldAirTimeZone])
	if err := s.keepOrdering(ctx, request.WorkID, &series); err != nil {
		return AddResult{}, fmt.Errorf("tv: numbering by the chosen ordering: %w", err)
	}
	s.addSceneNumbers(ctx, &series)
	s.addOrderNumbers(ctx, &series)
	monitored, err := s.Reader.SeasonMonitoring(ctx, request.WorkID)
	if err != nil {
		return AddResult{}, err
	}
	seriesWanted := false
	for season, on := range monitored {
		seriesWanted = seriesWanted || (season > 0 && on)
	}
	wants := func(episode Episode) bool {
		if episode.Season == 0 || episode.Special {
			return false
		}
		if on, held := monitored[episode.Season]; held {
			return on
		}
		return seriesWanted && (s.MonitorNewSeasons == nil || s.MonitorNewSeasons(request.CategoryID))
	}
	now := s.Clock.Now()
	write := ToWrite(series, WriteOptions{NewPart: wants, Now: now, Grace: s.grace()})
	write.Force = request.Force
	write.RefreshOf = request.WorkID
	stored, err := s.Series.Upsert(ctx, now, write)
	if errors.Is(err, library.ErrWorkGone) {
		return AddResult{}, nil
	}
	if err != nil {
		return AddResult{}, err
	}
	seasons, err := s.ensureSeasons(ctx, stored, series, wants, request.CategoryID, request.ProfileID, nil)
	if err != nil {
		return AddResult{}, err
	}
	pruned := s.pruneVanished(ctx, request.WorkID, series, write)
	return AddResult{WorkID: stored.WorkID, Episodes: len(series.Episodes), Seasons: seasons, Pruned: pruned, Series: series}, nil
}

// maxPruneShare is the most of a series' episodes one refresh may remove; more means the answer, not the series, changed.
const maxPruneShare = 0.25

// pruneVanished removes the episodes Skyhook, the aired numbering's source, stopped listing, when nothing holds on to
// them. It does nothing unless Skyhook answered and the series is numbered by the aired order, since any other source
// or ordering lists different episodes; a failure is logged and the refresh goes on.
func (s Service) pruneVanished(ctx context.Context, workID int64, series Series, write library.SeriesWrite) []string {
	if !slices.Contains(series.Sources, sourceSkyhook) || len(write.Parts) == 0 {
		return nil
	}
	if basis, err := s.numberedByOrdering(ctx, workID); err != nil || basis != "" {
		return nil
	}
	keep := make(map[string]bool, len(write.Parts))
	for _, part := range write.Parts {
		keep[part.MediaRef] = true
	}
	pruned, err := s.Series.PruneParts(ctx, workID, keep, maxPruneShare)
	if err != nil {
		s.warn("prune vanished episodes", workID, err)
		return nil
	}
	if len(pruned.Removed) > 0 && s.Logger != nil {
		s.Logger.Info("episodes the provider no longer lists were removed", slog.Int64("work_id", workID), slog.Any("episodes", pruned.Removed))
	}
	// The ones something holds on to stay, and the series page says the provider dropped them.
	if err := s.Series.SetDerivedField(ctx, s.Clock.Now(), workID, FieldRemovedUpstream, seasonEpisodeList(pruned.Stranded)); err != nil {
		s.warn("mark episodes removed upstream", workID, err)
	}
	return pruned.Removed
}

// FieldRemovedUpstream is the work field listing the episodes a provider no longer lists that the library keeps.
const FieldRemovedUpstream = "removed_upstream"

// seasonEpisodeList reads episode refs as a person does: "S01E05, S02E01".
func seasonEpisodeList(refs []string) string {
	labels := make([]string, len(refs))
	for index, ref := range refs {
		labels[index] = refLabel(ref)
	}
	return strings.Join(labels, ", ")
}

func (s Service) ensureSeasons(
	ctx context.Context, stored library.SeriesResult, series Series, wants func(Episode) bool, categoryID, profileID int64, addedBy *int64,
) (int, error) {
	monitored := map[int]bool{}
	seen := map[int]bool{}
	for _, episode := range series.Episodes {
		seen[episode.Season] = true
		if wants(episode) {
			monitored[episode.Season] = true
		}
	}
	// In season order, so the items' ids, and whatever picks the first item, do not depend on map order.
	for _, season := range slices.Sorted(maps.Keys(seen)) {
		_, err := s.Desired.EnsureSeasonItem(ctx, library.SeasonRequest{
			WorkID: stored.WorkID, MediaRef: SeasonRef(season), SortKey: "s" + fmt.Sprintf("%04d", season),
			CategoryID: categoryID, ProfileID: profileID, Monitored: monitored[season], AddedBy: addedBy,
		})
		if err != nil {
			return 0, fmt.Errorf("tv: season %d: %w", season, err)
		}
	}
	return len(seen), nil
}

// IsExcluded reports whether the user deleted this series and asked not to see it again.
func (s Service) IsExcluded(ctx context.Context, ids IDs) bool {
	excluded, err := s.Exclusions.Excluded(ctx, idWrites(ids))
	if err != nil {
		s.warn("exclusion check", ids.TVDB, err)
		return false
	}
	return excluded
}

// Candidate is one series a search found.
type Candidate struct {
	// TVDBID is TheTVDB's id; zero for a show only TMDB lists, which carries TMDBID instead.
	TVDBID   int64
	TMDBID   int64
	Title    string
	Year     int
	Network  string
	Status   Status
	Overview string
	Poster   string
	// AltTitles are other names providers give it (TMDB's original title), which a folder may be named by.
	AltTitles []string
	// Traits say which library it belongs in.
	Traits media.Traits
	// Listed are the names an alias list gives a series of this title.
	Listed []string
	// Known are the names of the folder that a list says this series goes by.
	Known []string
}

// names are every title the series goes by here, the listed ones included.
func (c Candidate) names() []string {
	names := append([]string{c.Title, trailingBrackets.ReplaceAllString(c.Title, "")}, c.AltTitles...)
	return append(append(names, c.Known...), c.Listed...)
}

// listedAs is what an alias list compares the series with.
func (c Candidate) listedAs() works.Candidate {
	ids := map[string]string{}
	if c.TVDBID > 0 {
		ids[ProviderTVDB] = strconv.FormatInt(c.TVDBID, 10)
	}
	if c.TMDBID > 0 {
		ids[ProviderTMDB] = strconv.FormatInt(c.TMDBID, 10)
	}
	return works.Candidate{IDs: ids, Titles: []string{c.Title, trailingBrackets.ReplaceAllString(c.Title, "")}}
}

// Search finds series by name (and premiere year, when known) through Skyhook, and through TMDB when a key is stored for shows TheTVDB does not list
// (new or announced ones); an empty answer is not an error. A TMDB hit already found at Skyhook, by name and year, is dropped.
func (s Service) Search(ctx context.Context, term string, year, limit int) ([]Candidate, error) {
	if s.Skyhook == nil && (s.TMDB == nil || !s.TMDB.Configured()) {
		return nil, ErrNoSource
	}
	var candidates []Candidate
	var skyhookErr error
	if s.Skyhook != nil {
		hits, err := s.Skyhook.Search(ctx, term)
		if err != nil {
			skyhookErr = fmt.Errorf("tv: search %q: %w", term, err)
		}
		for _, hit := range hits {
			candidate := Candidate{TVDBID: hit.TVDBID, TMDBID: hit.TMDBID, Title: hit.Title, Year: yearOf(hit.FirstAired), Network: hit.Network, Status: statusOf(hit.Status), Overview: hit.Overview}
			candidate.Traits = media.Traits{
				Genres: hit.Genres, OriginalLanguage: hit.OriginalLanguage, AniList: len(hit.AniListIDs) > 0, Rating: hit.ContentRating,
			}
			if hit.OriginalCountry != "" {
				candidate.Traits.OriginCountries = []string{hit.OriginalCountry}
			}
			for _, image := range hit.Images {
				if imageKind(image.CoverType) == "poster" {
					candidate.Poster = image.URL
					break
				}
			}
			candidates = append(candidates, candidate)
		}
	}
	extra, alternatives := s.searchTMDB(ctx, term, year, candidates)
	for i := range candidates {
		candidates[i].AltTitles = alternatives[searchKey(candidates[i].Title, candidates[i].Year)]
		if id := candidates[i].TMDBID; id > 0 {
			candidates[i].AltTitles = append(candidates[i].AltTitles, alternatives[tmdbKey(id)]...)
		}
	}
	if len(candidates)+len(extra) == 0 && skyhookErr != nil {
		return nil, skyhookErr
	}
	if skyhookErr != nil {
		// TMDB's hits alone carry no TheTVDB id, so no episode list can settle them: say why they are all there is.
		s.warn("skyhook search", 0, skyhookErr)
	}
	// Half the page at most, or a short page would hold TMDB's leftovers and not the show that was asked for.
	reserved := min(len(extra), maxTMDBOnlyHits, max(limit/2, limit-len(candidates)))
	candidates = append(candidates[:min(len(candidates), limit-reserved)], extra[:reserved]...)
	return candidates, nil
}

// searchTMDB lists TMDB's hits for a term that the earlier candidates do not already cover.
func (s Service) searchTMDB(ctx context.Context, term string, year int, have []Candidate) ([]Candidate, map[string][]string) {
	if s.TMDB == nil || !s.TMDB.Configured() {
		return nil, nil
	}
	hits, err := s.TMDB.Search(ctx, term, year)
	if err != nil {
		s.warn("tmdb search", 0, err)
		return nil, nil
	}
	alternatives := map[string][]string{}
	covered := make(map[string]bool, len(have))
	for _, candidate := range have {
		covered[searchKey(candidate.Title, candidate.Year)] = true
		if candidate.TMDBID > 0 {
			covered[tmdbKey(candidate.TMDBID)] = true
		}
	}
	var found []Candidate
	for _, hit := range hits {
		year := yearOf(hit.FirstAirDate)
		if covered[searchKey(hit.Name, year)] || covered[tmdbKey(hit.ID)] {
			if hit.OriginalName != "" && hit.OriginalName != hit.Name {
				// A series covered by its id may be listed under another title or year than TMDB's.
				key := searchKey(hit.Name, year)
				if covered[tmdbKey(hit.ID)] {
					key = tmdbKey(hit.ID)
				}
				alternatives[key] = append(alternatives[key], hit.OriginalName)
			}
			continue
		}
		found = append(found, Candidate{
			TMDBID: hit.ID, Title: hit.Name, Year: year, Overview: hit.Overview, Poster: tmdb.ImageURL(hit.PosterPath),
			Traits: media.Traits{Genres: tmdb.Genres(hit.GenreIDs), OriginalLanguage: hit.OriginalLanguage, OriginCountries: hit.OriginCountry},
		})
	}
	return found, alternatives
}

func tmdbKey(id int64) string { return "tmdb:" + strconv.FormatInt(id, 10) }

// searchKey names a hit by title without TheTVDB's "(US)" or "(2019)" disambiguation, and year.
func searchKey(title string, year int) string {
	return library.SortTitle(trailingBrackets.ReplaceAllString(title, "")) + "|" + strconv.Itoa(year)
}

var trailingBrackets = regexp.MustCompile(`\s*\([^)]*\)\s*$`)

// ParseID reads a provider id out of the decimal string a work stores it as.
func ParseID(externalID string) (int64, bool) {
	id, err := strconv.ParseInt(externalID, 10, 64)
	return id, err == nil && id > 0
}

func (s Service) grace() *library.AvailabilityGrace {
	if s.Grace == nil {
		return nil
	}
	grace := s.Grace()
	return &grace
}

func (s Service) kindType(categoryID int64) SeriesType {
	if s.DefaultType != nil {
		if own := s.DefaultType(categoryID); own != "" {
			return own
		}
	}
	if s.KindOf == nil {
		return SeriesStandard
	}
	return seriesTypeOfKind(s.KindOf(categoryID))
}

// inOrder lists the sources for merging: Skyhook first, which sets identity and numbering, then the rest as the order ranks
// them, so a lower provider only fills what a higher one left empty.
func inOrder(sources []Series, bySource map[string]Series, order []string) []Series {
	out := make([]Series, 0, len(sources))
	if series, ok := bySource[settings.TVSourceSkyhook]; ok {
		out = append(out, series)
	}
	for _, name := range order {
		if name == settings.TVSourceSkyhook {
			continue
		}
		if series, ok := bySource[name]; ok {
			out = append(out, series)
		}
	}
	return out
}

// untitled matches the names a provider gives an episode it has no title for.
var untitled = regexp.MustCompile(`(?i)^(?:episode|folge|aflevering|episodio|[eé]pisode)\s*[0-9]+$`)

// fillTitlesFromTVDB gives the episodes no source titled the name TheTVDB holds in the show's own language: Skyhook
// answers English only, so a German documentary comes back without any.
func (s Service) fillTitlesFromTVDB(ctx context.Context, series *Series, tvdbID int64) {
	if s.Orderings == nil || tvdbID == 0 {
		return
	}
	missing := func(title string) bool {
		return strings.TrimSpace(title) == "" || untitled.MatchString(strings.TrimSpace(title))
	}
	if !slices.ContainsFunc(series.Episodes, func(episode Episode) bool { return missing(episode.Title) }) {
		return
	}
	listed, err := s.Orderings.Episodes(ctx, tvdbID, "default")
	if err != nil {
		s.warn("tvdb", tvdbID, err)
		return
	}
	byID := map[int64]string{}
	byKey := map[Key]string{}
	for _, episode := range listed {
		if episode.Name == "" || untitled.MatchString(episode.Name) {
			continue
		}
		byID[episode.ID], byKey[Key{episode.SeasonNumber, episode.Number}] = episode.Name, episode.Name
	}
	for index := range series.Episodes {
		have := &series.Episodes[index]
		if !missing(have.Title) {
			continue
		}
		if name, found := byID[have.IDs[ProviderTVDB]]; found {
			have.Title = name
		} else if name, found := byKey[Key{have.Season, have.Number}]; found {
			have.Title = name
		}
	}
}

// translateSeriesFromTVDB gives the series the name and overview TheTVDB holds in the metadata language when that is not
// the series' own, keeping the name it had as an alias so releases and folders under it still match.
func (s Service) translateSeriesFromTVDB(ctx context.Context, series *Series, tvdbID int64) {
	if s.Orderings == nil || s.MetadataLanguage == nil || tvdbID == 0 {
		return
	}
	wanted := s.MetadataLanguage()
	if wanted == "" || language.Same(wanted, series.OriginalLanguage) {
		return
	}
	translation, found, err := s.Orderings.SeriesIn(ctx, tvdbID, wanted)
	if err != nil {
		s.warn("tvdb", tvdbID, err)
		return
	}
	if !found {
		return
	}
	if name := strings.TrimSpace(translation.Name); name != "" && name != series.Title {
		if series.Title != "" && !slices.Contains(series.Aliases, series.Title) {
			series.Aliases = append(series.Aliases, series.Title)
		}
		series.Title = name
	}
	if overview := strings.TrimSpace(translation.Overview); overview != "" {
		series.Overview = overview
	}
}

// translateTitlesFromTVDB gives each episode the title TheTVDB holds in the metadata language when that is not the
// series' own: the other sources answer one language, and a show watched in translation wants its titles in it.
func (s Service) translateTitlesFromTVDB(ctx context.Context, series *Series, tvdbID int64) {
	if s.Orderings == nil || s.MetadataLanguage == nil || tvdbID == 0 || len(series.Episodes) == 0 {
		return
	}
	wanted := s.MetadataLanguage()
	if wanted == "" || language.Same(wanted, series.OriginalLanguage) {
		return
	}
	listed, known, err := s.Orderings.EpisodesIn(ctx, tvdbID, "default", wanted)
	if err != nil {
		s.warn("tvdb", tvdbID, err)
		return
	}
	if !known {
		return
	}
	byID := map[int64]string{}
	byKey := map[Key]string{}
	for _, episode := range listed {
		if name := strings.TrimSpace(episode.Name); name != "" && !untitled.MatchString(name) {
			byID[episode.ID], byKey[Key{episode.SeasonNumber, episode.Number}] = name, name
		}
	}
	for index := range series.Episodes {
		have := &series.Episodes[index]
		name, found := byID[have.IDs[ProviderTVDB]]
		if !found {
			name, found = byKey[Key{have.Season, have.Number}]
		}
		if found && name != have.Title {
			have.Title = name
		}
	}
}
