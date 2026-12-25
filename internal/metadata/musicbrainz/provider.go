package musicbrainz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrNotFound is every source answering that an id does not exist: retired, not merely unreachable.
var ErrNotFound = errors.New("musicbrainz: not found at any source")

// ErrNoCapableSource says no configured source can answer the kind of lookup at all: a wiring gap, not an outage.
var ErrNoCapableSource = errors.New("musicbrainz: no source can answer this lookup")

// Priority is ADR-29's request-priority ladder: within one source's rate-limit bucket a
// lower level takes the next token first (httpx.WithPriority), so a user never waits behind a scan.
type Priority int

const (
	// PriorityInteractive is a work the user is looking at right now.
	PriorityInteractive Priority = iota + 1
	// PriorityIdentify is a file with no embedded MBID (stage 4's parser).
	PriorityIdentify
	// PriorityEnrich is a monitored item's normal background enrichment.
	PriorityEnrich
	// PriorityBackfill is everything else, in no particular hurry.
	PriorityBackfill
	// PriorityRefresh is ADR-29's staleness policy, lowest of all.
	PriorityRefresh
)

const (
	// cacheKindReleaseGroup and cacheKindRelease are internal/metadata/metacache's "kind"
	// for this package's two entities.
	cacheKindReleaseGroup = "musicbrainz:release-group:v3"
	cacheKindRelease      = "musicbrainz:release"
	// cacheKindSearch is a text search's result set, keyed on searchCacheKey
	// rather than an MBID -- there is no id to key it on until a search answers.
	cacheKindSearch = "musicbrainz:search"
	// cacheKindArtist is one artist's own detail, keyed on their MBID.
	cacheKindArtist = "musicbrainz:artist:v3"
	// cacheKindDiscography is one artist's release-group list keyed on MBID, refreshed by RefreshAfter since a discography grows unlike a release group's fixed facts.
	cacheKindDiscography = "musicbrainz:discography"
	// cacheKindReleases is every release of one release group, tracklists included.
	cacheKindReleases = "musicbrainz:releases"
	// cacheKindRecordingSearch is a recording search's result set, keyed like cacheKindSearch.
	cacheKindRecordingSearch = "musicbrainz:recording-search"
	// cacheKindVideoSearch is a video recording search's result set, keyed like cacheKindSearch.
	cacheKindVideoSearch = "musicbrainz:video-search"
	// cacheKindArtistVideos is one artist's VideoCatalogue keyed on MBID; it grows like a discography.
	cacheKindArtistVideos = "musicbrainz:artist-videos"
	// cacheKindReleaseSearch is a barcode or catalogue number search's result set.
	cacheKindReleaseSearch = "musicbrainz:release-search"
	// cacheKindRecording is one recording with the release groups it is on, keyed on its MBID.
	cacheKindRecording = "musicbrainz:recording"
	// cacheKindArtistSearch is an artist search's result set, keyed on query and limit.
	cacheKindArtistSearch = "musicbrainz:artist-search"
	// cacheKindReleaseGroupOf is the release group a release belongs to, keyed on the release's MBID.
	cacheKindReleaseGroupOf = "musicbrainz:release-group-of"
	cacheKindISRC           = "musicbrainz:isrc"
)

// Provider is ADR-29 end to end: sources in priority order with fall-through (ADR-13's breaker skips a down source) and a permanent cache in front.
type Provider struct {
	sources      []Source
	liveOrder    func(library int64) []string
	liveBootlegs func(library int64) bool
	cache        metacache.Cache
	clock        clock.Clock
	logger       *slog.Logger
	refreshAfter time.Duration
}

type libraryKey struct{}

type bootlegOnlyKey struct{}

const bootlegOnlyKeySuffix = "+bootleg-only"

// WithBootlegOnlyGroups asks the discography lookups under ctx to list bootleg-only release groups too.
func WithBootlegOnlyGroups(ctx context.Context) context.Context {
	return context.WithValue(ctx, bootlegOnlyKey{}, true)
}

// WithoutBootlegOnlyGroups asks them to leave those out, whatever the library's switch says.
func WithoutBootlegOnlyGroups(ctx context.Context) context.Context {
	return context.WithValue(ctx, bootlegOnlyKey{}, false)
}

// IncludesBootlegOnlyGroups says the discography under ctx also lists release groups whose releases are all bootlegs,
// promos or pseudo-releases.
func IncludesBootlegOnlyGroups(ctx context.Context) bool {
	include, _ := ctx.Value(bootlegOnlyKey{}).(bool)
	return include
}

// ForLibrary makes every lookup under ctx follow that music library's own source order; 0 is no library, the default order.
func ForLibrary(ctx context.Context, categoryID int64) context.Context {
	return context.WithValue(ctx, libraryKey{}, categoryID)
}

// LibraryOf answers the library ForLibrary put on ctx, 0 for none.
func LibraryOf(ctx context.Context) int64 {
	categoryID, _ := ctx.Value(libraryKey{}).(int64)
	return categoryID
}

// orderedSources answers the sources to try, in the library's order, for one call; read live, so a reorder in the
// interface applies at once. A source the order leaves out is dropped, a name no source provides ignored.
func (p Provider) orderedSources(library int64) []Source {
	if p.liveOrder == nil {
		return p.sources
	}
	order := p.liveOrder(library)
	if len(order) == 0 {
		return p.sources
	}
	byName := make(map[string]Source, len(p.sources))
	for _, source := range p.sources {
		byName[source.Name()] = source
	}
	ordered := make([]Source, 0, len(p.sources))
	for _, name := range order {
		if source, found := byName[name]; found {
			ordered = append(ordered, source)
			delete(byName, name)
		}
	}
	return ordered
}

// route is one lookup's sources in its library's order: the order names its cache entries, so one library's answer is
// never served to another that ranks the sources differently (documentation/reference/metadata-providers.md).
type route struct {
	sources []Source
	// tag suffixes every cache kind: the source names in order.
	tag string
	// lead is the first source able to answer this lookup; an entry cached before orders had tags is served only from it.
	lead string
}

// routeFor reads the order once for a lookup of capability C.
func routeFor[C any](ctx context.Context, p Provider) route {
	sources := p.orderedSources(LibraryOf(ctx))
	names := make([]string, len(sources))
	lead := ""
	for index, source := range sources {
		names[index] = source.Name()
		if _, capable := any(source).(C); capable && lead == "" {
			lead = source.Name()
		}
	}
	return route{sources: sources, tag: "@" + strings.Join(names, ">"), lead: lead}
}

// Config is what a Provider needs. Sources are tried in order -- ADR-29 puts the
// Servarr proxy first, direct MusicBrainz second, but this package does not care
// which or how many.
type Config struct {
	Sources []Source
	// LiveOrder answers the source names to try, in order, for a music library (0: none, the default order); called
	// once per lookup. Optional: nil keeps Sources' own order.
	LiveOrder func(library int64) []string
	// LiveBootlegs says whether a music library lists release groups that only exist as bootlegs; called once per
	// discography lookup. Optional: nil leaves them out.
	LiveBootlegs func(library int64) bool
	Cache        metacache.Cache
	Clock        clock.Clock
	Logger       *slog.Logger
	// RefreshAfter is how old a cache entry may be before it is treated as a miss
	// (ADR-29's staleness policy). Zero means never expire -- today's behaviour.
	RefreshAfter time.Duration
}

// New builds a Provider.
func New(config Config) Provider {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Provider{
		sources: config.Sources, liveOrder: config.LiveOrder, liveBootlegs: config.LiveBootlegs, cache: config.Cache, clock: config.Clock, logger: logger,
		refreshAfter: config.RefreshAfter,
	}
}

// Album answers a release group and one of its releases, cache first, at priority (see Priority).
func (p Provider) Album(
	ctx context.Context, priority Priority, releaseGroupMBID, releaseMBID string,
) (ReleaseGroup, Release, error) {
	ctx = httpx.WithPriorityAtLeast(ctx, httpx.Priority(priority))
	r := routeFor[Source](ctx, p)
	if rg, release, ok := p.cached(ctx, r, releaseGroupMBID, releaseMBID); ok {
		return rg, release, nil
	}
	// Both ids: a group asked about alone has no release id, and one retired group must not answer for every other.
	asked := releaseGroupMBID + "/" + releaseMBID
	if p.knownMissing(ctx, r, cacheKindRelease, asked) {
		return ReleaseGroup{}, Release{}, fmt.Errorf("musicbrainz: %s/%s: %w", releaseGroupMBID, releaseMBID, ErrNotFound)
	}

	type album struct {
		group   ReleaseGroup
		release Release
	}
	if !wantsFresh(ctx) {
		_, group, groupDone := p.cache.Borrow(ctx, cacheKindReleaseGroup+r.tag, releaseGroupMBID, p.refreshAfter)
		defer groupDone()
		_, release, releaseDone := p.cache.Borrow(ctx, cacheKindRelease+r.tag, releaseMBID, p.refreshAfter)
		defer releaseDone()
		if rg, borrowed, ok := p.cached(ctx, r, releaseGroupMBID, releaseMBID); ok && (group || release) {
			return rg, borrowed, nil
		}
	}
	answer, answered, errs := firstAnswer(ctx, p, r, func(ctx context.Context, source Source) (album, error) {
		rg, release, err := source.Album(ctx, releaseGroupMBID, releaseMBID)
		return album{rg, release}, err
	})
	if answered {
		p.remember(ctx, r, answer.Source.Name(), answer.Value.group, answer.Value.release)
		// An id merged into another answers under the new one; kept under the old too, or it is asked every time.
		if group := answer.Value.group; group.MBID != releaseGroupMBID {
			rememberJSON(ctx, p, r, answer.Source.Name(), cacheKindReleaseGroup, releaseGroupMBID, group)
		}
		if release := answer.Value.release; release.MBID != releaseMBID {
			rememberJSON(ctx, p, r, answer.Source.Name(), cacheKindRelease, releaseMBID, release)
		}
		return answer.Value.group, answer.Value.release, nil
	}
	if len(errs) > 0 && !outage(errs) {
		p.rememberMissing(ctx, r, cacheKindRelease, asked)
		return ReleaseGroup{}, Release{}, fmt.Errorf("musicbrainz: %s/%s: %w: %w",
			releaseGroupMBID, releaseMBID, ErrNotFound, errors.Join(errs...))
	}
	if rg, release, ok := p.staleAlbum(ctx, r, releaseGroupMBID, releaseMBID, errs); ok {
		return rg, release, nil
	}
	return ReleaseGroup{}, Release{}, fmt.Errorf("musicbrainz: no source answered for %s/%s: %w",
		releaseGroupMBID, releaseMBID, errors.Join(errs...))
}

// firstAnswer asks the route's sources able to answer C, in order, and stops at the first answer (metaresolve.FallThrough);
// every failure but a 404 is logged under the source that gave it.
func firstAnswer[C, T any](
	ctx context.Context, p Provider, r route, ask func(ctx context.Context, capable C) (T, error),
) (metaresolve.Answer[Source, T], bool, []error) {
	return metaresolve.FallThrough(ctx, r.sources, func(ctx context.Context, source Source) (T, bool, error) {
		capable, ok := any(source).(C)
		if !ok {
			var none T
			return none, false, nil
		}
		value, err := ask(ctx, capable)
		if err != nil && !notFound(err) {
			p.logger.WarnContext(ctx, "musicbrainz source failed", slog.String("source", source.Name()), slog.Any("error", err))
		}
		return value, true, err
	})
}

// errReleaseNotInGroup is the proxy's own way of saying a release does not exist: it answers the
// release group and leaves the release out, where direct MusicBrainz answers 404.
var errReleaseNotInGroup = errors.New("release not under its release group")

// errNoISRC is a source holding no recording with a release under an ISRC.
var errNoISRC = errors.New("no recording under the isrc")

// notFound reports a source answering that the id itself does not exist.
func notFound(err error) bool {
	var statusErr *httpx.StatusError
	return errors.As(err, &statusErr) && statusErr.Status == http.StatusNotFound || errors.Is(err, errReleaseNotInGroup) || errors.Is(err, errNoISRC)
}

// Search answers a release-group text search, cache first, trying only Searcher sources (ADR-29's proxy is not one), so it silently has fewer sources than Album.
func (p Provider) Search(
	ctx context.Context, priority Priority, artist, title string, limit int,
) ([]ReleaseGroupMatch, error) {
	key := searchCacheKey(artist, title, limit)
	call := lookup{kind: cacheKindSearch, key: key, what: fmt.Sprintf("search %q/%q", artist, title)}
	return through(ctx, p, priority, call, func(ctx context.Context, searcher Searcher) ([]ReleaseGroupMatch, error) {
		return searcher.SearchReleaseGroups(ctx, artist, title, limit)
	})
}

// SearchByQuery is Search's own free-text counterpart (todo 4.17, ADR-56):
// only sources implementing QuerySearcher are tried, same reasoning as Search
// itself -- the proxy does not implement it either.
func (p Provider) SearchByQuery(ctx context.Context, priority Priority, query string, limit int) ([]ReleaseGroupMatch, error) {
	call := lookup{kind: cacheKindSearch, key: queryCacheKey(query, limit), what: fmt.Sprintf("query search %q", query)}
	return through(ctx, p, priority, call, func(ctx context.Context, searcher QuerySearcher) ([]ReleaseGroupMatch, error) {
		return searcher.SearchReleaseGroupsByQuery(ctx, query, limit)
	})
}

// Releases answers every release of a release group with its tracklist, cache first, from
// the first source able to list them. Album identification asks it for every candidate.
func (p Provider) Releases(ctx context.Context, priority Priority, releaseGroupMBID string) ([]Release, error) {
	call := lookup{
		kind: cacheKindReleases, key: releaseGroupMBID, what: "listed releases of " + releaseGroupMBID, notFoundWhenAll404: true,
		noSource: fmt.Errorf("musicbrainz: no source can list releases (release group %s)", releaseGroupMBID),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, lister ReleaseLister) ([]Release, error) {
		return lister.Releases(ctx, releaseGroupMBID)
	})
}

// SearchArtists answers artists matching a name, cache first, from the first source able to search (revision 7.1); no capable source reads as found nothing, a wiring gap.
func (p Provider) SearchArtists(ctx context.Context, priority Priority, query string, limit int) ([]ArtistMatch, error) {
	call := lookup{kind: cacheKindArtistSearch, key: queryCacheKey(query, limit), what: fmt.Sprintf("artist search %q", query)}
	return through(ctx, p, priority, call, func(ctx context.Context, searcher ArtistSearcher) ([]ArtistMatch, error) {
		return searcher.SearchArtists(ctx, query, limit)
	})
}

// SearchRecordings answers recordings matching a track title (and artist, when known),
// each with the release groups it appears on, cache first. Only RecordingSearcher sources are tried.
func (p Provider) SearchRecordings(ctx context.Context, priority Priority, artist, title string, limit int) ([]RecordingMatch, error) {
	call := lookup{
		kind: cacheKindRecordingSearch, key: searchCacheKey(artist, title, limit),
		what: fmt.Sprintf("recording search %q/%q", artist, title),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, searcher RecordingSearcher) ([]RecordingMatch, error) {
		return searcher.SearchRecordingReleaseGroups(ctx, artist, title, limit)
	})
}

// SearchVideoRecordings answers the recordings flagged as video (music videos) matching a title and artist, cache first.
// Only VideoRecordingSearcher sources are tried.
func (p Provider) SearchVideoRecordings(ctx context.Context, priority Priority, artist, title string, limit int) ([]RecordingMatch, error) {
	call := lookup{
		kind: cacheKindVideoSearch, key: searchCacheKey(artist, title, limit),
		what: fmt.Sprintf("video recording search %q/%q", artist, title),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, searcher VideoRecordingSearcher) ([]RecordingMatch, error) {
		return searcher.SearchVideoRecordings(ctx, artist, title, limit)
	})
}

// ArtistVideos answers an artist's music videos and concert films, cache-first. Only ArtistVideoLister sources are tried.
func (p Provider) ArtistVideos(ctx context.Context, priority Priority, artistMBID string) (VideoCatalogue, error) {
	call := lookup{
		kind: cacheKindArtistVideos, key: artistMBID, what: "videos of artist " + artistMBID,
		noSource: fmt.Errorf("%w: list the videos of artist %s", ErrNoCapableSource, artistMBID),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, lister ArtistVideoLister) (VideoCatalogue, error) {
		return lister.ArtistVideos(ctx, artistMBID)
	})
}

// SearchReleases answers the release groups of the releases carrying a barcode or catalogue number, cache first.
// Only ReleaseSearcher sources are tried.
func (p Provider) SearchReleases(ctx context.Context, priority Priority, query ReleaseQuery, limit int) ([]ReleaseGroupMatch, error) {
	call := lookup{
		kind: cacheKindReleaseSearch, key: searchCacheKey(query.Barcode, query.CatalogNumber, limit),
		what: fmt.Sprintf("release search %+v", query),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, searcher ReleaseSearcher) ([]ReleaseGroupMatch, error) {
		return searcher.SearchReleases(ctx, query, limit)
	})
}

// ReleasesByBarcode is SearchReleases for a caller to whom "none" is proof: with no source able to search, it fails.
func (p Provider) ReleasesByBarcode(ctx context.Context, priority Priority, barcode string, limit int) ([]ReleaseGroupMatch, error) {
	call := lookup{
		kind: cacheKindReleaseSearch, key: searchCacheKey(barcode, "", limit), what: "releases of barcode " + barcode,
		noSource: ErrNoCapableSource,
	}
	return through(ctx, p, priority, call, func(ctx context.Context, searcher ReleaseSearcher) ([]ReleaseGroupMatch, error) {
		return searcher.SearchReleases(ctx, ReleaseQuery{Barcode: barcode}, limit)
	})
}

// Recording answers one recording and the release groups it is on, cache first; ErrNotFound when
// every source that can look recordings up answered 404. Only RecordingLookup sources are tried.
func (p Provider) Recording(ctx context.Context, priority Priority, mbid string) (RecordingMatch, error) {
	call := lookup{
		kind: cacheKindRecording, key: mbid, what: "recording " + mbid, notFoundWhenAll404: true,
		noSource: fmt.Errorf("musicbrainz: no source can look up a recording (mbid %s)", mbid),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, source RecordingLookup) (RecordingMatch, error) {
		return source.Recording(ctx, mbid)
	})
}

// ISRC answers the recordings an ISRC names with their release groups, cache first; ErrNotFound when no source holds it.
func (p Provider) ISRC(ctx context.Context, priority Priority, isrc string) ([]RecordingMatch, error) {
	call := lookup{
		kind: cacheKindISRC, key: isrc, what: "isrc " + isrc, notFoundWhenAll404: true,
		noSource: fmt.Errorf("%w: search recordings by isrc %s", ErrNoCapableSource, isrc),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, source ISRCLookup) ([]RecordingMatch, error) {
		return source.ISRC(ctx, isrc)
	})
}

// ReleaseGroupOf answers the release group a release belongs to, cache first; ErrNotFound when no source knows the release.
func (p Provider) ReleaseGroupOf(ctx context.Context, priority Priority, releaseMBID string) (string, error) {
	call := lookup{
		kind: cacheKindReleaseGroupOf, key: releaseMBID, what: "release group of " + releaseMBID, notFoundWhenAll404: true,
		noSource: fmt.Errorf("musicbrainz: no source can look up a release (mbid %s)", releaseMBID),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, source ReleaseGroupResolver) (string, error) {
		return source.ReleaseGroupOf(ctx, releaseMBID)
	})
}

// Artist answers one artist's own detail, cache-first, permanent like Album.
// Only sources implementing ArtistLookup are tried -- same reasoning as
// Search, the proxy's artist shape is unverified live.
func (p Provider) Artist(ctx context.Context, priority Priority, mbid string) (Artist, error) {
	call := lookup{
		kind: cacheKindArtist, key: mbid, what: "artist " + mbid, notFoundWhenAll404: true,
		noSource: fmt.Errorf("musicbrainz: no source can look up an artist (mbid %s)", mbid),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, source ArtistLookup) (Artist, error) {
		return source.Artist(ctx, mbid)
	})
}

// ArtistReleaseGroups answers an artist's full discography, cache-first. Only
// sources that implement Discography are tried, same reasoning as Search and
// Artist.
func (p Provider) ArtistReleaseGroups(ctx context.Context, priority Priority, artistMBID string) ([]ReleaseGroup, error) {
	key := artistMBID
	if _, asked := ctx.Value(bootlegOnlyKey{}).(bool); !asked && p.liveBootlegs != nil && p.liveBootlegs(LibraryOf(ctx)) {
		ctx = WithBootlegOnlyGroups(ctx)
	}
	// The switch names the cache entry: the same artist lists differently with and without bootleg-only groups.
	if IncludesBootlegOnlyGroups(ctx) {
		key = artistMBID + bootlegOnlyKeySuffix
	}
	call := lookup{
		kind: cacheKindDiscography, key: key, what: "discography " + artistMBID, notFoundWhenAll404: true,
		noSource: fmt.Errorf("%w: browse a discography (artist %s)", ErrNoCapableSource, artistMBID),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, discography Discography) ([]ReleaseGroup, error) {
		return discography.ArtistReleaseGroups(ctx, artistMBID)
	})
}

// ArtistReleaseGroupsByStatus answers the release groups of an artist that hold a release of one status
// ("promotion", "bootleg", "pseudo-release"), cache first.
func (p Provider) ArtistReleaseGroupsByStatus(ctx context.Context, priority Priority, artistMBID, status string) ([]ReleaseGroup, error) {
	call := lookup{
		kind: cacheKindDiscography, key: artistMBID + "+status:" + status, what: status + " releases of " + artistMBID, notFoundWhenAll404: true,
		noSource: fmt.Errorf("%w: browse releases by status (artist %s)", ErrNoCapableSource, artistMBID),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, lister StatusDiscography) ([]ReleaseGroup, error) {
		return lister.ArtistReleaseGroupsByStatus(ctx, artistMBID, status)
	})
}

// searchCacheKey normalises a search so spellings that differ in case share one cache
// entry -- the query itself is already case-insensitive, no reason the cache
// should be stricter than the thing it is caching.
func searchCacheKey(artist, title string, limit int) string {
	return fmt.Sprintf("%s\x1f%s\x1f%d",
		strings.ToLower(strings.TrimSpace(artist)), strings.ToLower(strings.TrimSpace(title)), limit)
}

// queryCacheKey is searchCacheKey's own free-text counterpart, prefixed so a
// query search can never collide with a fielded (artist, title) one sharing
// the same cache kind.
func queryCacheKey(query string, limit int) string {
	return fmt.Sprintf("q\x1f%s\x1f%d", strings.ToLower(strings.TrimSpace(query)), limit)
}

// cachedEntry reads the route's own entry; failing that, an entry cached before orders had tags, when the route's lead
// source gave it, since that answer is the same whichever order ranks that source first.
func (p Provider) cachedEntry(ctx context.Context, r route, kind, key string) (metacache.Entry, bool) {
	if wantsFresh(ctx) {
		return metacache.Entry{}, false
	}
	if entry, err := p.cache.Get(ctx, kind+r.tag, key); err == nil && !p.stale(entry) {
		return entry, true
	}
	entry, err := p.cache.Get(ctx, kind, key)
	if err != nil || p.stale(entry) || r.lead == "" || entry.Source != r.lead {
		return metacache.Entry{}, false
	}
	return entry, true
}

// storedEntry is cachedEntry for an outage: an entry past RefreshAfter still counts, unless a person asked for a fresh one.
func (p Provider) storedEntry(ctx context.Context, r route, kind, key string) (metacache.Entry, bool) {
	if wantsFresh(ctx) {
		return metacache.Entry{}, false
	}
	if entry, err := p.cache.Get(ctx, kind+r.tag, key); err == nil {
		return entry, true
	}
	entry, err := p.cache.Get(ctx, kind, key)
	return entry, err == nil && r.lead != "" && entry.Source == r.lead
}

// notFoundRetry is how long an id every source answered 404 for is not asked again; shorter than RefreshAfter, so a
// release MusicBrainz adds later is found within a day.
const notFoundRetry = 24 * time.Hour

// cacheKindMissing holds the ids every source answered 404 for, keyed on the kind, the sources asked and the id.
const cacheKindMissing = "musicbrainz:missing"

func missingKey(kind, key string) string { return kind + "\x1f" + key }

func (p Provider) knownMissing(ctx context.Context, r route, kind, key string) bool {
	if wantsFresh(ctx) {
		return false
	}
	entry, err := p.cache.Get(ctx, cacheKindMissing, missingKey(kind+r.tag, key))
	return err == nil && p.clock.Now().Sub(entry.FetchedAt) < notFoundRetry
}

func (p Provider) rememberMissing(ctx context.Context, r route, kind, key string) {
	entry := metacache.Entry{Source: "none", FetchedAt: p.clock.Now()}
	if err := p.cache.Set(ctx, cacheKindMissing, missingKey(kind+r.tag, key), entry); err != nil {
		p.logger.WarnContext(ctx, "musicbrainz: cache write failed", slog.String("kind", cacheKindMissing), slog.Any("error", err))
	}
}

// outage says the sources failed for a reason other than "no such id".
func outage(errs []error) bool {
	return slices.ContainsFunc(errs, func(err error) bool { return !notFound(err) })
}

// staleJSON answers the stored copy of kind/key when every source failed and one of them was an outage; the copy is
// older than RefreshAfter, but data MusicBrainz holds changes rarely.
func staleJSON[T any](ctx context.Context, p Provider, r route, kind, key string, errs []error) (T, bool) {
	var value T
	if !outage(errs) {
		return value, false
	}
	entry, ok := p.storedEntry(ctx, r, kind, key)
	if !ok || json.Unmarshal([]byte(entry.Body), &value) != nil {
		return value, false
	}
	p.logger.InfoContext(ctx, "musicbrainz: sources failed, serving a stored answer", slog.String("kind", kind), slog.String("age", p.clock.Now().Sub(entry.FetchedAt).String()))
	return value, true
}

func (p Provider) staleAlbum(ctx context.Context, r route, releaseGroupMBID, releaseMBID string, errs []error) (ReleaseGroup, Release, bool) {
	rg, rgFound := staleJSON[ReleaseGroup](ctx, p, r, cacheKindReleaseGroup, releaseGroupMBID, errs)
	release, releaseFound := staleJSON[Release](ctx, p, r, cacheKindRelease, releaseMBID, errs)
	return rg, release, rgFound && releaseFound
}

func (p Provider) cached(ctx context.Context, r route, releaseGroupMBID, releaseMBID string) (ReleaseGroup, Release, bool) {
	rgEntry, ok := p.cachedEntry(ctx, r, cacheKindReleaseGroup, releaseGroupMBID)
	if !ok {
		return ReleaseGroup{}, Release{}, false
	}
	releaseEntry, ok := p.cachedEntry(ctx, r, cacheKindRelease, releaseMBID)
	if !ok {
		return ReleaseGroup{}, Release{}, false
	}

	var rg ReleaseGroup
	var release Release
	if json.Unmarshal([]byte(rgEntry.Body), &rg) != nil || json.Unmarshal([]byte(releaseEntry.Body), &release) != nil {
		// A cache row this package itself wrote should always decode; treated as
		// a miss rather than a hard failure, since a re-fetch always recovers.
		return ReleaseGroup{}, Release{}, false
	}
	return rg, release, true
}

type freshKey struct{}

// WithFresh makes every lookup under ctx skip the cache and ask a source, then cache that answer:
// what a person's "refresh metadata" means, as opposed to RefreshAfter's staleness policy.
func WithFresh(ctx context.Context) context.Context { return context.WithValue(ctx, freshKey{}, true) }

func wantsFresh(ctx context.Context) bool {
	fresh, _ := ctx.Value(freshKey{}).(bool)
	return fresh
}

// stale reports whether entry is old enough to force a re-fetch. RefreshAfter
// zero means never -- today's permanent-cache behaviour, so existing callers
// that leave it unset are unaffected.
func (p Provider) stale(entry metacache.Entry) bool {
	return p.refreshAfter > 0 && p.clock.Now().Sub(entry.FetchedAt) >= p.refreshAfter
}

func (p Provider) remember(ctx context.Context, r route, source string, rg ReleaseGroup, release Release) {
	rememberJSON(ctx, p, r, source, cacheKindReleaseGroup, rg.MBID, rg)
	rememberJSON(ctx, p, r, source, cacheKindRelease, release.MBID, release)
}

// cachedJSON reads the route's cache entry as T; a refresh, a miss, a stale entry or an undecodable body is a miss.
func cachedJSON[T any](ctx context.Context, p Provider, r route, kind, key string) (T, bool) {
	var value T
	entry, ok := p.cachedEntry(ctx, r, kind, key)
	if !ok || json.Unmarshal([]byte(entry.Body), &value) != nil {
		return value, false
	}
	return value, true
}

// rememberJSON stores value under the route's order; a failed write only costs a later re-fetch.
func rememberJSON[T any](ctx context.Context, p Provider, r route, source, kind, key string, value T) {
	body, err := json.Marshal(value)
	if err != nil {
		return
	}
	if err := p.cache.Set(ctx, kind+r.tag, key, metacache.Entry{Source: source, Body: string(body), FetchedAt: p.clock.Now()}); err != nil {
		p.logger.WarnContext(ctx, "musicbrainz: cache write failed", slog.String("kind", kind), slog.Any("error", err))
	}
}

// cacheKindLabel is one label's details; cacheKindLabelCatalogue its release groups.
const (
	cacheKindLabel          = "musicbrainz:label"
	cacheKindLabelCatalogue = "musicbrainz:label-catalogue"
)

// Label answers one label's details, cache-first, from the sources that can look one up.
func (p Provider) Label(ctx context.Context, priority Priority, mbid string) (Label, error) {
	call := lookup{
		kind: cacheKindLabel, key: mbid, what: "label " + mbid, notFoundWhenAll404: true,
		noSource: fmt.Errorf("musicbrainz: no source can look up a label (mbid %s)", mbid),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, source LabelLookup) (Label, error) {
		return source.Label(ctx, mbid)
	})
}

// cacheKindSeries is the series a release group is part of.
const cacheKindSeries = "musicbrainz:release-group-series"

// ReleaseGroupSeries answers the series a release group is part of, cache-first, from the sources that can look them up;
// cached says no source was asked, so a caller can spend its own request budget only on the rest.
func (p Provider) ReleaseGroupSeries(ctx context.Context, priority Priority, releaseGroupMBID string) (series []Series, cached bool, err error) {
	ctx = httpx.WithPriorityAtLeast(ctx, httpx.Priority(priority))
	r := routeFor[SeriesLookup](ctx, p)
	if found, ok := cachedJSON[[]Series](ctx, p, r, cacheKindSeries, releaseGroupMBID); ok {
		return found, true, nil
	}
	answer, answered, errs := firstAnswer(ctx, p, r, func(ctx context.Context, lookup SeriesLookup) ([]Series, error) {
		return lookup.ReleaseGroupSeries(ctx, releaseGroupMBID)
	})
	if answered {
		rememberJSON(ctx, p, r, answer.Source.Name(), cacheKindSeries, releaseGroupMBID, answer.Value)
		return answer.Value, false, nil
	}
	if len(errs) == 0 {
		return nil, false, fmt.Errorf("musicbrainz: no source can look up series (release group %s)", releaseGroupMBID)
	}
	if stale, ok := staleJSON[[]Series](ctx, p, r, cacheKindSeries, releaseGroupMBID, errs); ok {
		return stale, false, nil
	}
	return nil, false, fmt.Errorf("musicbrainz: no source answered series of %s: %w", releaseGroupMBID, errors.Join(errs...))
}

// CollectionReleaseGroups answers a public collection's release groups, asked fresh (a collection changes under its
// owner) through the same sources, buckets and pace as every other MusicBrainz call.
func (p Provider) CollectionReleaseGroups(ctx context.Context, priority Priority, collectionMBID string) ([]ReleaseGroup, error) {
	ctx = httpx.WithPriorityAtLeast(ctx, httpx.Priority(priority))
	r := routeFor[CollectionCatalogue](ctx, p)
	answer, answered, errs := firstAnswer(ctx, p, r, func(ctx context.Context, catalogue CollectionCatalogue) ([]ReleaseGroup, error) {
		return catalogue.CollectionReleaseGroups(ctx, collectionMBID)
	})
	if answered {
		return answer.Value, nil
	}
	if len(errs) == 0 {
		return nil, fmt.Errorf("musicbrainz: no source can browse a collection (mbid %s)", collectionMBID)
	}
	if !outage(errs) {
		return nil, fmt.Errorf("musicbrainz: collection %s: %w", collectionMBID, ErrNotFound)
	}
	return nil, fmt.Errorf("musicbrainz: no source answered collection %s: %w", collectionMBID, errors.Join(errs...))
}

// LabelReleaseGroups answers what a label released, cache-first, from the sources that can browse it.
func (p Provider) LabelReleaseGroups(ctx context.Context, priority Priority, labelMBID string) ([]ReleaseGroup, error) {
	call := lookup{
		kind: cacheKindLabelCatalogue, key: labelMBID, what: "label catalogue " + labelMBID,
		noSource: fmt.Errorf("musicbrainz: no source can browse a label (mbid %s)", labelMBID),
	}
	return through(ctx, p, priority, call, func(ctx context.Context, catalogue LabelCatalogue) ([]ReleaseGroup, error) {
		return catalogue.LabelReleaseGroups(ctx, labelMBID)
	})
}
