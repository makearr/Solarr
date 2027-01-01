// Package musicbrainz is ADR-29's provider: a Servarr proxy first, direct musicbrainz.org as the fallback ADR-13's breaker falls over to, both normalised and cached in metacache; wired directly into internal/media/music until stage 9 extracts MetadataProvider (architecture section 8.2).
package musicbrainz

import "context"

// ReleaseGroup is work-level data: Solarr's work_external_id provider
// "musicbrainz:release-group" (internal/media/music).
type ReleaseGroup struct {
	MBID  string
	Title string
	// PrimaryType is MusicBrainz's own vocabulary (Album, EP, Single, ...),
	// stored as-is -- interpreting it into work_classification is the caller's
	// job (ADR-23: core carries no media-type logic).
	PrimaryType string
	// FirstReleaseDate is a partial date (YYYY, YYYY-MM or YYYY-MM-DD), exactly
	// as MusicBrainz's own work_date convention allows.
	FirstReleaseDate string
	// Disambiguation is MusicBrainz's comment telling release groups of one title apart, usually empty.
	Disambiguation string
	// SecondaryTypes is MusicBrainz's own vocabulary ("Compilation", "Live",
	// "Remix", "DJ-mix", "Mixtape/Street", "Soundtrack", ...), stored as-is --
	// what subscription.expand (section 19.6) filters a discography on.
	SecondaryTypes []string
	// ArtistCredit is who the release group credits, in credit order --
	// ADR-32's role="artist" credit (§19.5's "role-rich credits").
	ArtistCredit []ArtistCredit
	// Genres are the release group's own genre tags with MusicBrainz's vote
	// count, best first -- ADR-33's tag system, source "musicbrainz".
	Genres []Genre
	// Tags are the folksonomy votes, a genre fallback where curated Genres are empty; Aliases are
	// other titles (localised, search hints). Both are empty from a source that does not carry them.
	Tags    []Genre
	Aliases []string
	// Rating is absent (zero) from a source that does not carry it.
	Rating Rating
	// WikidataQID comes from the release group's "wikidata" URL relation (ADR-8's bridge, as Artist.WikidataQID) for a work-level description.
	WikidataQID string
}

// ArtistCredit is one credited artist on a release group.
type ArtistCredit struct {
	MBID string
	// Name is as credited, ArtistName the artist's own: an album may credit an older stage name.
	Name       string
	ArtistName string
}

// Genre is one release group's genre tag, with MusicBrainz's own vote count --
// the closest thing to a ranking a caller has.
type Genre struct {
	Name  string
	Count int
}

// Rating is a release group's community rating: MusicBrainz's own 0 to 5 scale, and how many voted. The zero value is no rating.
type Rating struct {
	Value float64
	Votes int
}

// Artist is a MusicBrainz artist's own detail: ADR-32's person facts. Fetched
// separately from ReleaseGroup.ArtistCredit, which only carries a name and id
// -- person_external_id provider "musicbrainz:artist".
type Artist struct {
	// Localised are the aliases MusicBrainz marks with a locale; empty from a source that names aliases only.
	Localised      []LocalisedName
	MBID           string
	Name           string
	SortName       string
	Disambiguation string
	// Type is MusicBrainz's own vocabulary ("Person", "Group", "Orchestra",
	// "Choir", ...), stored as-is, same reasoning as ReleaseGroup.PrimaryType.
	Type    string
	Gender  string
	Country string
	// Area is MusicBrainz's broadest place (usually a country-level area);
	// BeginArea is the more specific "born in" location, when known.
	Area      string
	BeginArea string
	// Born and Died are partial dates, MusicBrainz's life-span begin/end.
	Born string
	Died string
	// WikidataQID is extracted from the artist's "wikidata" URL relation, when
	// one exists -- the cross-provider identity bridge (ADR-8) a real
	// biography needs, since MusicBrainz itself has no biography field.
	WikidataQID string
	// Genres are the artist's own voted genres; an album with none of its own takes them.
	Genres []Genre
	// Aliases are the other names MusicBrainz knows the artist by (renames, stage names, transliterations).
	Aliases []string
}

// Release is edition-level data: work_external_id provider "musicbrainz:release".
type Release struct {
	MBID  string
	Title string
	// Status is MusicBrainz's own vocabulary (official, promotion, bootleg,
	// pseudo-release), lowercased. It is the closest thing a Release has to a
	// "kind of edition" and becomes edition.kind.
	Status string
	// Date, Country, LabelName, CatalogueNumber and Barcode are release attributes as the source reported them; a source that did not answer leaves the field empty (the proxy has no catalogue number or barcode).
	Date      string
	Country   string
	LabelName string
	// LabelMBID is the label's own id, empty from a source that names labels only.
	LabelMBID       string
	CatalogueNumber string
	Barcode         string
	// Disambiguation names the edition ("deluxe edition", "2011 remaster"); Packaging, Language
	// and Script are MusicBrainz's own values, empty from a source that does not answer them.
	Disambiguation string
	Packaging      string
	Language       string
	Script         string
	Media          []Medium
}

// Medium is one disc or side within a Release.
type Medium struct {
	// Position is the disc number, 1-based.
	Position int
	Format   string
	// Title is the disc's own name ("Live in Berlin"), empty for most discs.
	Title  string
	Tracks []Track
}

// LocalisedName is one alias in a locale ("en", "ja_Latn"); Primary is MusicBrainz's own choice within it.
type LocalisedName struct {
	Name, Locale string
	// Type is "Artist name", "Legal name", "Search hint" or empty.
	Type    string
	Primary bool
}

// Track is one recording's appearance on one medium: work_part_external_id
// provider "musicbrainz:recording" once resolved to a work_part.
type Track struct {
	// Position is the track's 1-based place on its medium -- what work_part's
	// sort_key is padded from, never the printed Number, which is a vinyl side
	// letter as often as a plain digit ("A1").
	Position int
	// Optional is a hidden pregap or a video track: matched when a file is tagged for it, never owed.
	Optional      bool
	Number        string
	Title         string
	DurationMs    int64
	RecordingMBID string
	// ArtistCredit is who the track credits; empty from a source that does not answer it.
	ArtistCredit []ArtistCredit
	ISRCs        []string
}

// Source is one place to ask (ADR-29): the Servarr proxy or direct MusicBrainz; Album returns release group and releases together as the proxy does, releaseMBID selects the release, and a missing match is an error, not an empty Release.
type Source interface {
	// Name is the ADR-13 rate-limit and circuit-breaker bucket key.
	Name() string
	Album(ctx context.Context, releaseGroupMBID, releaseMBID string) (ReleaseGroup, Release, error)
}

// ReleaseGroupMatch is one search result: a plausible release group plus the
// credited artist name(s), which internal/identify/parse's Identity does not carry an
// MBID for and a caller needs to weigh a match against (section 10.2).
type ReleaseGroupMatch struct {
	ReleaseGroup
	ArtistCredit string
	// ArtistNames are the credited artists' own names, which a credit may spell differently.
	ArtistNames string
}

// ISRCLookup is an optional Source capability: only musicbrainz.org answers by ISRC.
type ISRCLookup interface {
	ISRC(ctx context.Context, isrc string) ([]RecordingMatch, error)
}

// StatusDiscography is an optional Source capability: an artist's release groups holding a release of one status.
type StatusDiscography interface {
	ArtistReleaseGroupsByStatus(ctx context.Context, artistMBID, status string) ([]ReleaseGroup, error)
}

// Searcher is an optional Source capability (text search, not MBID lookup); the proxy's search shape is unverified (only direct MusicBrainz is confirmed), so Provider.Search tries only sources asserting it.
type Searcher interface {
	SearchReleaseGroups(ctx context.Context, artist, title string, limit int) ([]ReleaseGroupMatch, error)
}

// ReleaseQuery names a release by what is printed on it: a barcode, else a catalogue number.
type ReleaseQuery struct {
	Barcode, CatalogNumber string
}

// ReleaseSearcher is an optional Source capability: the release groups of the releases that carry a barcode or
// catalogue number.
type ReleaseSearcher interface {
	SearchReleases(ctx context.Context, query ReleaseQuery, limit int) ([]ReleaseGroupMatch, error)
}

// RecordingSearcher is an optional Source capability: the release groups carrying a
// recording that matches a track title, for folders whose album tags are missing.
type RecordingSearcher interface {
	SearchRecordingReleaseGroups(ctx context.Context, artist, title string, limit int) ([]RecordingMatch, error)
}

// VideoRecordingSearcher is an optional Source capability: recordings MusicBrainz marks as video (music videos), with their release groups.
type VideoRecordingSearcher interface {
	SearchVideoRecordings(ctx context.Context, artist, title string, limit int) ([]RecordingMatch, error)
}

// VideoCatalogue is the videos MusicBrainz lists for one artist: recordings flagged video (music videos) and the live
// release groups with a video release (concert films).
type VideoCatalogue struct {
	Recordings []RecordingMatch
	Concerts   []ReleaseGroup
}

// ArtistVideoLister is an optional Source capability: an artist's VideoCatalogue.
type ArtistVideoLister interface {
	ArtistVideos(ctx context.Context, artistMBID string) (VideoCatalogue, error)
}

// RecordingLookup is an optional Source capability: one recording by id and the release groups it is on.
type RecordingLookup interface {
	Recording(ctx context.Context, mbid string) (RecordingMatch, error)
}

// ReleaseGroupResolver is an optional Source capability: the release group a release belongs to.
type ReleaseGroupResolver interface {
	ReleaseGroupOf(ctx context.Context, releaseMBID string) (string, error)
}

// RecordingMatch is one recording search result and every release group it appears on.
type RecordingMatch struct {
	RecordingMBID string
	Title         string
	ArtistCredit  string
	DurationMs    int64
	ReleaseGroups []ReleaseGroup
}

// QuerySearcher is Searcher's free-text counterpart (todo 4.17, ADR-56): a Discover query is not split into artist and title, and AND-ing a raw string over both fields mostly misses; optional like Searcher.
type QuerySearcher interface {
	SearchReleaseGroupsByQuery(ctx context.Context, query string, limit int) ([]ReleaseGroupMatch, error)
}

// ArtistMatch is one hit from an artist search: enough to show a person in a
// result list and to look the rest up once chosen, never the full Artist.
type ArtistMatch struct {
	Artist
	// Score is MusicBrainz's own 0-100 relevance for the query. Kept as given
	// rather than normalised: it orders one search's results and means nothing
	// across searches.
	Score int
}

// ArtistSearcher is an optional capability for finding an artist by name to add one not in the library (ADR-56, revision 7.1); the proxy's artist search is unverified.
type ArtistSearcher interface {
	SearchArtists(ctx context.Context, query string, limit int) ([]ArtistMatch, error)
}

// ArtistLookup is an optional capability for full artist detail beyond ReleaseGroup.ArtistCredit's name and id; the proxy's artist shape is unverified.
type ArtistLookup interface {
	Artist(ctx context.Context, mbid string) (Artist, error)
}

// ReleaseLister is an optional Source capability: every release of a release
// group, each with its tracklist -- what choosing an edition for an album
// identified only at release-group level compares the files against.
type ReleaseLister interface {
	Releases(ctx context.Context, releaseGroupMBID string) ([]Release, error)
}

// Label is one record label (or imprint) as MusicBrainz knows it.
type Label struct {
	MBID string
	Name string
	// Type is MusicBrainz's own vocabulary ("Original Production", "Imprint", "Holding", ...).
	Type    string
	Country string
	Founded string
	Defunct string
	Aliases []string
}

// LabelLookup is an optional Source capability: one label's own details.
type LabelLookup interface {
	Label(ctx context.Context, mbid string) (Label, error)
}

// Series is a MusicBrainz series a release group is part of; Type is MusicBrainz's own ("Release group series", ...).
type Series struct {
	MBID, Name, Type string
}

// SeriesLookup is an optional Source capability: the series a release group is part of (its series relations).
type SeriesLookup interface {
	ReleaseGroupSeries(ctx context.Context, releaseGroupMBID string) ([]Series, error)
}

// LabelCatalogue is an optional Source capability: the release groups a label released, browsed by its releases.
type LabelCatalogue interface {
	LabelReleaseGroups(ctx context.Context, labelMBID string) ([]ReleaseGroup, error)
}

// CollectionCatalogue is an optional Source capability: the release groups of a public MusicBrainz collection.
type CollectionCatalogue interface {
	CollectionReleaseGroups(ctx context.Context, collectionMBID string) ([]ReleaseGroup, error)
}

// Discography is an optional capability returning every release group credited to an artist by browse, for subscription.expand (section 19.6, todo 4.4) to admit per group; the proxy is unverified for it.
type Discography interface {
	ArtistReleaseGroups(ctx context.Context, artistMBID string) ([]ReleaseGroup, error)
}
