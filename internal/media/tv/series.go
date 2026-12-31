// Package tv is the TV module (stage 8): what a series and its episodes are, read from providers and merged
// field by field (ADR-8). Core sees works and parts only; the vocabulary here stays in this package (ADR-23).
package tv

import "time"

// Status is where a series stands in its run.
type Status string

// The three states Sonarr shows.
const (
	StatusContinuing Status = "continuing"
	StatusEnded      Status = "ended"
	StatusUpcoming   Status = "upcoming"
)

// Provider names, as stored in work_external_id and work_field.
const (
	ProviderTVDB   = "tvdb"
	ProviderTVmaze = "tvmaze"
	ProviderTMDB   = "tmdb"
	ProviderIMDb   = "imdb"
	ProviderTVRage = "tvrage"
	ProviderAniDB  = "anidb"
	ProviderMAL    = "mal"
	// ProviderAniList is the AniList media id.
	ProviderAniList = "anilist"
	// ProviderXEM labels the scene numbers TheXEM maps.
	ProviderXEM = "thexem"
)

// IDs are the identifiers one series carries at the providers; zero or empty means unknown.
type IDs struct {
	TVDB, TVmaze, TMDB int64
	// TVRage is the id of the closed site some indexers still tag releases with.
	TVRage int64
	IMDb   string
	// Wikidata is the item (Q...) Wikidata records for the series, whose English article the work links to.
	Wikidata   string
	AniDB, MAL []int64
	AniList    []int64
}

// AirTime is the series' usual local air time and where it is read.
type AirTime struct {
	Hour, Minute int
	// Timezone is an IANA name; empty when only the clock time is known.
	Timezone string
	// Guessed is true when the zone comes from the network's country, not from a provider.
	Guessed bool
}

// Confidence says how far an availability time can be trusted (section 19.2).
type Confidence string

// The four levels work_part.available_confidence stores.
const (
	ConfidenceHigh    Confidence = "high"
	ConfidenceMedium  Confidence = "medium"
	ConfidenceLow     Confidence = "low"
	ConfidenceUnknown Confidence = "unknown"
)

// Episode is one episode or special under the provider's own numbering.
type Episode struct {
	Season int
	Number int
	// Absolute is the running count across seasons, 0 when the provider has none.
	Absolute int
	Title    string
	Overview string
	// AirDate is the local date, yyyy-MM-dd; empty when unscheduled.
	AirDate string
	// AirUTC is the instant it airs, zero when only a date is known.
	AirUTC        time.Time
	AirConfidence Confidence
	AirBasis      string
	RuntimeMin    int
	Image         string
	// AiredBeforeSeason and AiredBeforeEpisode place a special between regular episodes; zero when unplaced.
	AiredBeforeSeason, AiredBeforeEpisode int
	// Special is true for season 0 and for extras a provider flags as specials.
	Special bool
	// IDs maps provider to that provider's episode id.
	IDs map[string]int64
	// AltTitles are the episode's title in other languages, for matching files named in them.
	AltTitles []AltTitle
	// Scene is the number scene releases carry for the episode; nil unless TheXEM maps it.
	Scene *SceneNumber
	// Orders is the episode's place in each other ordering where it differs from its own.
	Orders map[string]Key
	// Places is the episode's number as each other source gave it.
	Places map[string]Key
}

// SceneNumber is an episode's place in the scene's numbering; Absolute is zero when TheXEM gives none.
type SceneNumber struct{ Season, Number, Absolute int }

// AltTitle is an episode's title in one language (a two-letter code).
type AltTitle struct{ Language, Title string }

// Key is the (season, number) pair an episode is found by.
type Key struct{ Season, Number int }

// EpisodeRating is one episode's score, 0 to 10, and how many votes it rests on.
type EpisodeRating struct {
	Score float64
	Votes int
}

// Season carries a season's artwork.
type Season struct {
	Number int    `json:"number"`
	Poster string `json:"poster,omitempty"`
	Banner string `json:"banner,omitempty"`
}

// Person is a cast member and the character played.
type Person struct {
	Name      string `json:"name"`
	Character string `json:"character,omitempty"`
	Image     string `json:"image,omitempty"`
}

// Credit roles a series stores, in the credit table's vocabulary.
const (
	RoleActor             = "actor"
	RoleGuestStar         = "guest_star"
	RoleCreator           = "creator"
	RoleShowrunner        = "showrunner"
	RoleDirector          = "director"
	RoleWriter            = "writer"
	RoleExecutiveProducer = "executive_producer"
	RoleProducer          = "producer"
	RoleComposer          = "composer"
)

// Credit is one person's part in a series: the whole run, or one episode when Season and Episode are set.
type Credit struct {
	TMDBID int64
	Name   string
	Image  string
	Role   string
	// Character is the part played; empty for crew.
	Character string
	// Order ranks cast within the series or episode, 0 first.
	Order int
	// Season and Episode scope a credit to one episode (guest stars, directors, writers); zero means the series.
	Season, Episode int
	// EpisodeAirDate guards the scope: the credit is dropped when the merged episode aired on another date.
	EpisodeAirDate string
	// Episodes is how many episodes the person appears in, 0 when unknown.
	Episodes int
}

// NetworkRef is a broadcaster or streamer with the provider's id for it.
type NetworkRef struct {
	TMDBID  int64
	Name    string
	Country string
	Logo    string
}

// Image is one piece of series artwork of a kind: poster, banner, fanart, logo, clearart.
type Image struct {
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Source string `json:"source,omitempty"`
}

// ProviderRating is one source's score of a series, 0 to 10.
type ProviderRating struct {
	Provider string
	Score    float64
	Votes    int
}

// Series is one show, merged from every source that knew it.
type Series struct {
	IDs             IDs
	Title           string
	Aliases         []string
	Overview        string
	Year            int
	FirstAired      string
	LastAired       string
	Status          Status
	RuntimeMin      int
	Network         string
	OriginalNetwork string
	AirTime         *AirTime
	Genres          []string
	ContentRating   string
	Rating          float64
	RatingVotes     int
	// Ratings are the score each source gave, first source first; Merge fills them.
	Ratings          []ProviderRating
	OriginalLanguage string
	OriginalCountry  string
	Seasons          []Season
	Cast             []Person
	Credits          []Credit
	Networks         []NetworkRef
	Keywords         []string
	Images           []Image
	Episodes         []Episode
	// EpisodeRatings are the episodes' own scores by number; they never add an episode.
	EpisodeRatings map[Key]EpisodeRating
	// TMDBEpisodes is TMDB's own list; it becomes Episodes only for a series no other source lists episodes for.
	TMDBEpisodes []Episode
	// Type is what kind of series this is, as detected; a person's own choice is kept apart, as a manual field.
	Type SeriesType
	// Basis names the provider and ordering the episode numbers follow ("tvdb:aired"); empty means TheTVDB's aired order.
	Basis string
	// OrdersRead names the other orderings that answered, whose stored places a write replaces.
	OrdersRead []string
	// DiscGroups are TMDB's episode groups that follow a disc order.
	DiscGroups []string
	// Entries are the anime registry entries a source described; EntriesRead says their numbering was made afresh.
	Entries     []AnimeEntry
	EntriesRead bool
	// Sources lists the providers that contributed, in priority order.
	Sources []string
	// Failed lists the sources that were asked and answered an error, not "no such series".
	Failed []string
	// NumberingDisagrees lists the seasons in which more than a quarter of the episodes of two sources, paired by number, are not the same episode.
	NumberingDisagrees []int
	// SceneMapped says TheXEM answered for the series, so its write replaces the scene numbers stored before.
	SceneMapped bool
}
