package movie

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/mediaserver"
	"github.com/makearr/Solarr/internal/metadata/fanart"
	"github.com/makearr/Solarr/internal/metadata/imdbdata"
	"github.com/makearr/Solarr/internal/metadata/mdblist"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
	"github.com/makearr/Solarr/internal/metadata/omdb"
	"github.com/makearr/Solarr/internal/metadata/radarrmeta"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/logthrottle"
)

// ErrNoSource means no provider could be asked or none knew the movie.
var ErrNoSource = errors.New("movie: no metadata source answered")

// TMDBSource is the TMDB client as the service needs it.
type TMDBSource interface {
	Configured() bool
	Movie(ctx context.Context, id int64) (tmdb.Movie, error)
	SearchMovies(ctx context.Context, term string, year, page int) ([]tmdb.MovieHit, error)
	FindMovieByIMDb(ctx context.Context, imdbID string) (tmdb.MovieHit, error)
	Collection(ctx context.Context, id int64) (tmdb.CollectionDetail, error)
	CollectionNames(ctx context.Context, id int64) ([]tmdb.LocalName, error)
	MovieTitles(ctx context.Context, id int64) ([]string, error)
}

// ProxySource is Radarr's keyless metadata service as the service needs it.
type ProxySource interface {
	Movie(ctx context.Context, tmdbID int64) (radarrmeta.Movie, error)
	ByIMDb(ctx context.Context, imdbID string) (radarrmeta.Movie, error)
	Search(ctx context.Context, term string, year int) ([]radarrmeta.Movie, error)
}

// Service reads movies from the providers and keeps them in the library. Either source may be nil.
type Service struct {
	TMDB  TMDBSource
	Proxy ProxySource
	// Wikidata gives the ids its item records, steering the other providers to the right film; nil asks none.
	Wikidata IDBridge
	// MDBList, OMDb, Fanart and TVDB are asked where the library's order lists them; nil asks none.
	MDBList RatingsSource
	OMDb    PlotSource
	Fanart  ArtSource
	// IMDb is IMDb's downloaded ratings dataset; nil, or never downloaded, answers none.
	IMDb DatasetRatings
	// Records answers the definition-file provider of a key, nil for one that is not (or no longer) active.
	Records func(key string) RecordProvider
	// Local asks the media servers the library takes metadata from; nil asks none.
	Local mediaserver.LocalAsker
	TVDB  TVDBSource
	// Priority is the instance's provider order, PriorityFor a library's own; nil follows the next, then TMDB before Radarr.
	Priority    func() []string
	PriorityFor func(categoryID int64) []string
	// Country picks the certification a movie shows; "US" when it answers nothing.
	Country func() string
	// AvailabilityOf answers a library's default minimum availability; nil takes Radarr's "released".
	AvailabilityOf func(categoryID int64) Availability
	Series         library.Series
	Reader         library.SeriesReader
	Desired        library.Desired
	Franchises     library.Franchises
	Exclusions     library.Exclusions
	Clock          clock.Clock
	Logger         *slog.Logger
}

func (s Service) country() string {
	if s.Country != nil {
		return s.Country()
	}
	return ""
}

func (s Service) warn(source string, id int64, err error) {
	if s.Logger != nil {
		s.Logger.Warn("movie metadata source failed", slog.String("source", source), slog.Int64("id", id), slog.Any("error", err),
			// One line per source per window: a source that is down fails for every film in a sweep.
			slog.Any("throttle", logthrottle.Key("movie-source:"+source)))
	}
}

// Fetch merges every source that knows the movie (ADR-8) in the instance's order; see FetchFor.
func (s Service) Fetch(ctx context.Context, ids IDs) (Movie, error) {
	return s.FetchFor(ctx, 0, ids)
}

// otherTitles are a search hit's names beyond those the search answered with; none when TMDB cannot be asked.
func (s Service) otherTitles(ctx context.Context, tmdbID int64) []string {
	if s.TMDB == nil || !s.TMDB.Configured() || tmdbID == 0 {
		return nil
	}
	titles, err := s.TMDB.MovieTitles(ctx, tmdbID)
	if err != nil {
		s.warn("tmdb", tmdbID, err)
	}
	return titles
}

// order is the providers a library asks, best first: its own, else the instance's, else TMDB then Radarr's service.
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
	return settings.DefaultMovieSources
}

// FetchFor merges every source the library asks that knows the movie, the first supplying what it holds and each later
// one only filling what is missing. A failing source is skipped; only all failing is an error.
func (s Service) FetchFor(ctx context.Context, categoryID int64, ids IDs) (Movie, error) {
	order := media.FastAddOrder(ctx, s.order(categoryID))
	ids = s.completeIDs(ctx, s.bridgeIDs(ctx, ids, order))
	// Each source has its own rate bucket and none uses an id another supplied here, so they are asked at once.
	replies := metaresolve.AskAll(ctx, order, func(ctx context.Context, name string) (Movie, error) {
		if strings.HasPrefix(name, settings.LocalSourcePrefix) {
			if answer, ok := s.askLocal(ctx, categoryID, name, ids); ok {
				return answer, nil
			}
			return Movie{}, errNoAnswer
		}
		if s.recordProvider(name) != nil {
			if answer, ok := s.askRecord(ctx, name, ids); ok {
				return answer, nil
			}
			return Movie{}, errNoAnswer
		}
		return s.askSource(ctx, name, ids)
	})
	answers := map[string]Movie{}
	var failed []string
	for _, reply := range replies {
		switch {
		case reply.Err == nil:
			answers[reply.Source] = reply.Value
		case metaresolve.Outage(reply.Err, errNoAnswer):
			failed = append(failed, reply.Source)
		}
	}
	var movie Movie
	found := false
	for _, name := range order {
		answer, ok := answers[name]
		switch {
		case !ok:
		case !found:
			movie, found = answer, true
		default:
			movie = Merge(movie, answer)
		}
	}
	// A film no source could name is not known: Wikidata alone answered six films of a Radarr with a date and no title.
	if !found || movie.Title == "" {
		return Movie{}, ErrNoSource
	}
	movie.IDs.TMDB, movie.IDs.IMDb = cmp.Or(movie.IDs.TMDB, ids.TMDB), cmp.Or(movie.IDs.IMDb, ids.IMDb)
	movie.Year = cmp.Or(movie.Year, movie.spareYear)
	movie.OriginalLanguage = cmp.Or(movie.OriginalLanguage, movie.spareLanguage)
	if len(movie.Genres) == 0 {
		movie.Genres = movie.spareGenres
	}
	movie.Failed = failed
	return movie, nil
}

// DatasetRatings is IMDb's ratings dataset as the service needs it.
type DatasetRatings interface {
	Rating(ctx context.Context, title string) (score float64, votes int64, err error)
}

// askMore asks one of the providers beyond TMDB and Radarr's service; one without a key, or that knows nothing, answers none.
func (s Service) askMore(ctx context.Context, name string, ids IDs) (Movie, bool) {
	report := func(err error, missing ...error) bool {
		for _, quiet := range missing {
			if errors.Is(err, quiet) {
				return false
			}
		}
		if err != nil {
			s.warn(name, ids.TMDB, err)
			return false
		}
		return true
	}
	switch name {
	case settings.SourceWikidata:
		if s.Wikidata != nil && ids.TMDB > 0 {
			id := strconv.FormatInt(ids.TMDB, 10)
			facts, err := s.Wikidata.FactsOf(ctx, wikidata.FactFilm, []string{id})
			found, known := facts[id]
			return FromWikidata(found), report(err) && known
		}
	case settings.MovieSourceMDBList:
		if s.MDBList != nil && s.MDBList.Configured() {
			media, err := s.MDBList.Movie(ctx, ids.TMDB, ids.IMDb)
			return FromMDBList(media), report(err, mdblist.ErrNotFound)
		}
	case settings.MovieSourceIMDb:
		if s.IMDb != nil && ids.IMDb != "" {
			score, votes, err := s.IMDb.Rating(ctx, ids.IMDb)
			return Movie{Ratings: []Rating{{Provider: "imdb", Score: score, Votes: votes}}, Sources: []string{settings.MovieSourceIMDb}}, report(err, imdbdata.ErrNotFound)
		}
	case settings.MovieSourceOMDb:
		if s.OMDb != nil && s.OMDb.Configured() && ids.IMDb != "" {
			movie, err := s.OMDb.Movie(ctx, ids.IMDb)
			return FromOMDb(movie), report(err, omdb.ErrNotFound)
		}
	case settings.MovieSourceFanart:
		if s.Fanart != nil && s.Fanart.Configured() {
			art, err := s.Fanart.Movie(ctx, ids.TMDB, ids.IMDb)
			return FromFanart(art), report(err, fanart.ErrNotFound)
		}
	case settings.TVSourceTVDB:
		if s.TVDB == nil {
			return Movie{}, false
		}
		remote := ids.IMDb
		if remote == "" && ids.TMDB > 0 {
			remote = strconv.FormatInt(ids.TMDB, 10)
		}
		id, found, err := s.TVDB.MovieByRemoteID(ctx, remote)
		if !report(err, tvdb.ErrNotFound) || !found {
			return Movie{}, false
		}
		movie, err := s.TVDB.Movie(ctx, id)
		return FromTVDB(movie), report(err, tvdb.ErrNotFound)
	}
	return Movie{}, false
}

// errNoAnswer marks a source that had nothing to say; the reason was logged where it arose.
var errNoAnswer = errors.New("movie source gave no answer")

// askSource asks one source of the order: TMDB, Radarr's service, or one of the extra sources.
func (s Service) askSource(ctx context.Context, name string, ids IDs) (Movie, error) {
	switch name {
	case settings.MovieSourceTMDB:
		if ids.TMDB > 0 && s.TMDB != nil && s.TMDB.Configured() {
			answer, err := s.TMDB.Movie(ctx, ids.TMDB)
			switch {
			case err == nil:
				return FromTMDB(answer, s.country()), nil
			case !errors.Is(err, tmdb.ErrNotFound):
				s.warn("tmdb", ids.TMDB, err)
				return Movie{}, err
			}
		}
	case settings.MovieSourceRadarr:
		if s.Proxy != nil && (ids.TMDB > 0 || ids.IMDb != "") {
			answer, err := s.askProxy(ctx, ids)
			switch {
			case err == nil:
				return FromRadarr(answer, s.country()), nil
			case !errors.Is(err, radarrmeta.ErrNotFound):
				s.warn("radarr", ids.TMDB, err)
				return Movie{}, err
			}
		}
	default:
		if answer, ok := s.askMore(ctx, name, ids); ok {
			return answer, nil
		}
	}
	return Movie{}, errNoAnswer
}

func (s Service) askProxy(ctx context.Context, ids IDs) (radarrmeta.Movie, error) {
	if ids.TMDB > 0 {
		return s.Proxy.Movie(ctx, ids.TMDB)
	}
	return s.Proxy.ByIMDb(ctx, ids.IMDb)
}

// IDBridge is Wikidata as a fetch asks it: the ids its item records for a film, and what it says of it.
type IDBridge interface {
	MovieIDs(ctx context.Context, tmdb int64, imdb string) (wikidata.WorkIDs, bool, error)
	FactsOf(ctx context.Context, kind wikidata.FactKind, ids []string) (map[string]wikidata.WorkFacts, error)
}

// Warmer is Wikidata read in bulk ahead of the lookups that follow.
type Warmer interface {
	Warm(ctx context.Context, kind wikidata.FactKind, ids []string) error
}

// WarmWikidata reads at once what Wikidata says of every film about to be refreshed whose library asks it, so each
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
		if provider, err := s.Reader.ProviderIDs(ctx, candidate.WorkID); err == nil && provider[ProviderTMDB] != "" {
			ids = append(ids, provider[ProviderTMDB])
		}
	}
	if err := warmer.Warm(ctx, wikidata.FactFilm, ids); err != nil {
		s.warn("wikidata", 0, err)
	}
}

// bridgeIDs fills in the ids Wikidata's item records and the film lacks; first in the library's order, Wikidata also
// replaces the IMDb id it disagrees with. TMDB's id, when known, is what found the item and is never changed.
func (s Service) bridgeIDs(ctx context.Context, ids IDs, order []string) IDs {
	at := slices.Index(order, settings.SourceWikidata)
	if s.Wikidata == nil || at < 0 {
		return ids
	}
	found, ok, err := s.Wikidata.MovieIDs(ctx, ids.TMDB, ids.IMDb)
	if err != nil {
		s.warn("wikidata", ids.TMDB, err)
		return ids
	}
	if !ok {
		return ids
	}
	if ids.TMDB == 0 {
		ids.TMDB = found.TMDB
	}
	if found.IMDb != "" && (ids.IMDb == "" || at == 0) {
		ids.IMDb = found.IMDb
	}
	ids.Wikidata = cmp.Or(ids.Wikidata, found.QID)
	return ids
}

// completeIDs finds TMDB's id from an IMDb id when only that is known and TMDB can map it.
func (s Service) completeIDs(ctx context.Context, ids IDs) IDs {
	if ids.TMDB > 0 || ids.IMDb == "" || s.TMDB == nil || !s.TMDB.Configured() {
		return ids
	}
	hit, err := s.TMDB.FindMovieByIMDb(ctx, ids.IMDb)
	if err != nil {
		if !errors.Is(err, tmdb.ErrNotFound) {
			s.warn("tmdb", 0, err)
		}
		return ids
	}
	ids.TMDB = hit.ID
	return ids
}

// Candidate is one movie a search found.
type Candidate struct {
	TMDBID int64
	IMDbID string
	Title  string
	// OriginalTitle is the title in the film's own language, empty when the provider gives none.
	OriginalTitle string
	Year          int
	Overview      string
	Poster        string
	// Traits say which library it belongs in.
	Traits media.Traits
	// Listed are the names an alias list gives a film of this title.
	Listed []string
	// Known are the names of the folder or file that a list says this film goes by.
	Known []string
}

// names are every title the film goes by here, the listed ones included.
func (c Candidate) names() []string {
	return slices.Concat([]string{c.Title, c.OriginalTitle}, c.Known, c.Listed)
}

// listedAs is what an alias list compares the film with.
func (c Candidate) listedAs() works.Candidate {
	ids := map[string]string{ProviderIMDb: c.IMDbID}
	if c.TMDBID > 0 {
		ids[ProviderTMDB] = strconv.FormatInt(c.TMDBID, 10)
	}
	return works.Candidate{IDs: ids, Titles: []string{c.Title, c.OriginalTitle}}
}

// ref is the provider and id the film is stored and added under: TMDB's, else IMDb's.
func (c Candidate) ref() (provider, externalID string) {
	if c.TMDBID == 0 {
		return ProviderIMDb, c.IMDbID
	}
	return ProviderTMDB, strconv.FormatInt(c.TMDBID, 10)
}

// is says both are the same film.
func (c Candidate) is(other Candidate) bool {
	return c.TMDBID == other.TMDBID && (c.TMDBID != 0 || c.IMDbID == other.IMDbID)
}

// Search finds movies by name through TMDB, else Radarr's service, which is also asked for a name TMDB finds nothing
// under; an empty answer is not an error.
func (s Service) Search(ctx context.Context, term string, year, limit int) ([]Candidate, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, nil
	}
	var failure error
	answered := false
	if s.TMDB != nil && s.TMDB.Configured() {
		hits, err := s.searchTMDB(ctx, term, year, limit)
		if err == nil {
			candidates := make([]Candidate, 0, len(hits))
			for _, hit := range hits {
				candidates = append(candidates, Candidate{
					TMDBID: hit.ID, Title: hit.Title, OriginalTitle: hit.OriginalTitle, Year: yearOf(hit.ReleaseDate), Overview: hit.Overview, Poster: tmdb.ImageURL(hit.PosterPath),
					Traits: media.Traits{Genres: tmdb.Genres(hit.GenreIDs), OriginalLanguage: hit.OriginalLanguage},
				})
			}
			// With a year the caller widens the search itself, and Radarr's service answers other years.
			if len(candidates) > 0 || year != 0 {
				return capped(candidates, limit), nil
			}
			answered = true
		} else {
			failure = err
			s.warn("tmdb", 0, err)
		}
	}
	if s.Proxy != nil {
		hits, err := s.Proxy.Search(ctx, term, year)
		if err == nil {
			candidates := make([]Candidate, 0, len(hits))
			for _, hit := range hits {
				candidates = append(candidates, Candidate{
					TMDBID: hit.TMDBID, IMDbID: hit.IMDbID, Title: hit.Title, Year: hit.Year, Overview: hit.Overview, Poster: posterOf(hit.Images),
					Traits: media.Traits{Genres: hit.Genres, OriginalLanguage: hit.OriginalLanguage, Rating: radarrCertification(hit, "US")},
				})
			}
			return capped(candidates, limit), nil
		}
		failure = err
		s.warn("radarr", 0, err)
	}
	if answered {
		return nil, nil
	}
	if failure != nil {
		return nil, fmt.Errorf("movie: search %q: %w", term, failure)
	}
	return nil, ErrNoSource
}

func posterOf(images []radarrmeta.Image) string {
	for _, image := range images {
		if strings.EqualFold(image.CoverType, "poster") {
			return image.URL
		}
	}
	return ""
}

// searchTMDB reads as many of TMDB's 20-hit pages as the limit needs, stopping at a short page.
func (s Service) searchTMDB(ctx context.Context, term string, year, limit int) ([]tmdb.MovieHit, error) {
	var hits []tmdb.MovieHit
	for page := 1; page == 1 || len(hits) < limit; page++ {
		found, err := s.TMDB.SearchMovies(ctx, term, year, page)
		if err != nil {
			if page > 1 {
				return hits, nil
			}
			return nil, err
		}
		hits = append(hits, found...)
		if len(found) < tmdb.SearchPageSize {
			break
		}
	}
	return hits, nil
}

func capped(candidates []Candidate, limit int) []Candidate {
	if limit > 0 && len(candidates) > limit {
		return candidates[:limit]
	}
	return candidates
}

// AddRequest is one movie a person asked to hold.
type AddRequest struct {
	IDs        IDs
	CategoryID int64
	ProfileID  int64
	Monitor    MonitorOption
	// Availability is the person's own choice of when the movie is wanted; empty takes the library's.
	Availability Availability
	AddedBy      *int64
	// Fallback is stored when no metadata source knows the movie; nil refuses the add then.
	Fallback *Movie
}

// AddResult is what an add stored.
type AddResult struct {
	WorkID  int64
	ItemID  int64
	Created bool
	Movie   Movie
}

// availability is the minimum availability a movie of the library starts with.
func (s Service) availability(categoryID int64, chosen Availability) Availability {
	if chosen.Valid() {
		return chosen
	}
	if s.AvailabilityOf != nil {
		if library := s.AvailabilityOf(categoryID); library.Valid() {
			return library
		}
	}
	return DefaultAvailability
}

// Add stores a movie and its one wanted item. Adding what the library already holds is not an error: the movie is
// refreshed and its item left as it is (Invariant 71).
func (s Service) Add(ctx context.Context, request AddRequest) (AddResult, error) {
	monitor := request.Monitor
	if monitor == "" {
		monitor = MonitorMovieOnly
	}
	if !monitor.Valid() {
		return AddResult{}, fmt.Errorf("movie: unknown monitor option %q", monitor)
	}
	movie, err := s.FetchFor(ctx, request.CategoryID, request.IDs)
	recordOnly := errors.Is(err, ErrNoSource) && request.Fallback != nil
	if recordOnly {
		movie, err = *request.Fallback, nil
	}
	if err != nil {
		return AddResult{}, err
	}
	now := s.Clock.Now()
	availability := s.availability(request.CategoryID, request.Availability)
	write := ToWrite(movie, WriteOptions{Availability: availability, Now: now, Country: s.country()})
	// Another app's record alone: marked until a provider knows the film.
	if recordOnly {
		write.Mark = library.MarkProvisional
	}
	stored, err := s.Series.Upsert(ctx, now, write)
	if err != nil {
		return AddResult{}, err
	}
	if request.Availability.Valid() && request.Availability != s.availability(request.CategoryID, "") {
		if err := s.Series.SetManualField(ctx, now, stored.WorkID, FieldMinimumAvailability, string(request.Availability)); err != nil {
			return AddResult{}, err
		}
	}
	item, err := s.Desired.EnsureAlbumItem(ctx, library.AlbumRequest{
		WorkID: stored.WorkID, CategoryID: request.CategoryID, ProfileID: request.ProfileID,
		Monitored: monitor != MonitorNone, AddedBy: request.AddedBy, RequiredWithoutParts: 1,
	})
	if err != nil {
		return AddResult{}, fmt.Errorf("movie: wanted item: %w", err)
	}
	return AddResult{WorkID: stored.WorkID, ItemID: item.ID, Created: stored.Created, Movie: movie}, nil
}

// RefreshRequest names a movie the library holds.
type RefreshRequest struct {
	WorkID     int64
	CategoryID int64
	// Force rewrites the film in full although the providers answered what is stored.
	Force bool
}

// Refresh reads a movie the library holds again. Monitoring and the person's own fields are untouched.
func (s Service) Refresh(ctx context.Context, request RefreshRequest) (AddResult, error) {
	provider, err := s.Reader.ProviderIDs(ctx, request.WorkID)
	if err != nil {
		return AddResult{}, err
	}
	ids := IDs{IMDb: provider[ProviderIMDb]}
	ids.TMDB, _ = strconv.ParseInt(provider[ProviderTMDB], 10, 64)
	movie, err := s.FetchFor(ctx, request.CategoryID, ids)
	if err != nil {
		return AddResult{}, err
	}
	// TMDB holds the credits, keywords and images: a refresh built on the fallback's shorter lists would replace them.
	if slices.Contains(movie.Failed, settings.MovieSourceTMDB) {
		return AddResult{}, fmt.Errorf("movie: refresh of work %d skipped, %s did not answer: %w", request.WorkID, settings.MovieSourceTMDB, media.ErrSourceUnavailable)
	}
	manual, err := s.Reader.ManualFields(ctx, request.WorkID)
	if err != nil {
		return AddResult{}, err
	}
	now := s.Clock.Now()
	availability := s.availability(request.CategoryID, Availability(manual[FieldMinimumAvailability]))
	write := ToWrite(movie, WriteOptions{Availability: availability, Now: now, Country: s.country()})
	write.Force = request.Force
	write.RefreshOf = request.WorkID
	stored, err := s.Series.Upsert(ctx, now, write)
	if errors.Is(err, library.ErrWorkGone) {
		return AddResult{}, nil
	}
	if err != nil {
		return AddResult{}, err
	}
	return AddResult{WorkID: stored.WorkID, Movie: movie}, nil
}

// ApplyMonitor sets a movie's monitoring as Radarr's Monitor choice says. "Movie and collection" also monitors the
// franchise it belongs to, which the franchise pass then fills with the other films.
func (s Service) ApplyMonitor(ctx context.Context, _, workID int64, option MonitorOption) error {
	if !option.Valid() {
		return fmt.Errorf("movie: unknown monitor option %q", option)
	}
	items, err := s.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := s.Desired.SetItemMonitored(ctx, item.ID, option != MonitorNone); err != nil {
			return err
		}
	}
	if option == MonitorMovieAndCollection {
		return s.Franchises.SetMonitoredOf(ctx, workID, true)
	}
	return nil
}

// IsExcluded reports whether the user deleted this movie and asked not to see it again.
func (s Service) IsExcluded(ctx context.Context, ids IDs) bool {
	excluded, err := s.Exclusions.Excluded(ctx, idWrites(ids))
	if err != nil {
		s.warn("exclusion check", ids.TMDB, err)
		return false
	}
	return excluded
}
