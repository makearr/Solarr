// Package media is the registry of media types: what core asks instead of naming one (ADR-23).
package media

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/cutoff"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/acquiring/rss"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/naming"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Key names a media type and equals category.media_type.
type Key string

// Term is one word of a media type's vocabulary, singular and plural.
type Term struct {
	One  string
	Many string
}

// Vocabulary is what a media type calls the base entities; a zero Term means the type has none.
type Vocabulary struct {
	Work         Term
	Part         Term
	Group        Term
	LeadPeople   Term
	Organisation Term
}

// Role is one way a person is credited on a work of this media type.
type Role struct {
	Key   string
	Label string
	// Lead marks the role a work is listed under, for a type that has one.
	Lead       bool
	Followable bool
	// PartScoped roles are credited per part, not per work.
	PartScoped bool
	// Character roles carry the name of who was played.
	Character bool
}

// Choice is one value a follow option may take.
type Choice struct {
	Key   string
	Label string
}

// FollowOption is one setting of a follow the media type declares, stored under Key in the follow's filters.
type FollowOption struct {
	Key   string
	Label string
	// Many options take a list of choices, the others exactly one.
	Many    bool
	Choices []Choice
	Default []string
	// Subject limits the option to follows of a "person" or an "organisation"; empty is both.
	Subject string
	// Help says in one sentence what a choice leads to, where the labels do not.
	Help string
}

// ProgramExtensions are files that run: in a release of pictures, sound or video they are never what was asked for.
var ProgramExtensions = []string{".exe", ".lnk", ".scr", ".bat", ".cmd", ".msi", ".com", ".pif", ".vbs", ".js", ".jar", ".ps1"}

// AddID names one stored id key an add takes, and the metadata source whose id it is.
type AddID struct{ Source, Key string }

// Descriptor is everything about a media type that is data: sent to the web interface as it is.
type Descriptor struct {
	Key   Key
	Label string
	// VideoKinds are the library kinds made of video works, whose optional video subtypes are on from the start.
	VideoKinds []string
	// TargetFamily is the group of types whose files are alike and so share their quality targets ("video", "book");
	// empty is a family of its own, named by the type.
	TargetFamily string
	// PageArchives says the type's files are archives of page images, which only CBZ targets fit.
	PageArchives bool
	// RefusedPayload are the extensions no release of the type may list; nil refuses none.
	RefusedPayload []string `json:"-"`
	// LossyAudio are the extensions that cannot be lossless: a release named lossless listing only such audio is refused.
	LossyAudio []string `json:"-"`
	// TargetLabel tags the shipped target a new library starts with; empty is the preferred one.
	TargetLabel string
	// MetadataSources is the provider order a library of the type starts with.
	MetadataSources []string `json:"-"`
	// Providers are the metadata providers its libraries may order, ExtraProviders those serving them outside the order.
	Providers      []string `json:"-"`
	ExtraProviders []string `json:"-"`
	// NothingToPlace says in the type's words why a unit committed by hand brought nothing; "" is said generically.
	NothingToPlace string `json:"-"`
	// NoStartingLanguages says a new library of the type prefers no language until a person sets one.
	NoStartingLanguages bool `json:"-"`
	// TakesSpokenRecordings says audiobooks and audio dramas belong in a library of the type, not where they were looked up.
	TakesSpokenRecordings bool `json:"-"`
	// FetchesOwnPictures says the type queues its pictures itself, so no sweep is queued after other jobs.
	FetchesOwnPictures bool `json:"-"`
	// AddIDs are, per add kind and best first, the stored id keys an add of it takes; no other key names the thing.
	AddIDs map[string][]AddID `json:"-"`
	// Adult says every library of the type holds adult content, which the interface hides and confirms.
	Adult bool
	// OptionalVideoSubtypes are the video subtypes a library of the type may switch on as wanted (music videos beside albums).
	OptionalVideoSubtypes []string
	Vocabulary            Vocabulary
	Levels                []model.Level
	Roles                 []Role
	// FollowOptions are the settings a follow of a person or organisation offers in this type's libraries.
	FollowOptions []FollowOption
	// FollowSubjects are what a follow here can be made of, "person" or "organisation"; none offers no follow.
	FollowSubjects []string
	// FollowsEverything says a person's follow takes all they made unless the person asks for new works only.
	FollowsEverything bool
	// FollowFamily groups the types whose people come from one kind of source, so one dialog follows into all of them.
	FollowFamily string
	// Facets are the type's own fields of its entities, beyond the base ones.
	Facets []Facet
	// MonitorOptions are the ways a whole work can be monitored at once (Sonarr's "future episodes"), when a type has them.
	MonitorOptions []Choice
	// SearchTerms are the words a person may search with instead of a work's own, when a type takes them.
	SearchTerms []Choice
	// WorkImage is the shape a work's picture has: an album's square cover, a series' tall poster.
	WorkImage ImageShape
	// AddKinds are what a person looks up and adds to a library of the type: albums and artists, series.
	AddKinds []Choice
	// WantedGrain is what Wanted lists: works (Lidarr's albums) or parts (Sonarr's episodes).
	WantedGrain WantedGrain
	// DuplicatesByName says a duplicate is one recording under any work, matched by artist, title and length (music);
	// otherwise two files are duplicates only when they cover the same part.
	DuplicatesByName bool
	// NamesAnime says anime are held as works of this type, so an anime title dump names them.
	NamesAnime bool `json:"-"`
	// WeeklyReleases says the type's source lists each week's releases (WeeklyReleasing).
	WeeklyReleases bool
	// VideoFiles says the type's files are video, so the perceptual-hash similarity report applies to its libraries.
	VideoFiles bool
	// RetagsReleases says a work's files can be moved to another release of it.
	RetagsReleases bool
	// AdoptsVideoWorks says a library of the type takes another video type's work moved into it: the work leaves its
	// type, its files are filed again by this type's scan, and a move back restores it.
	AdoptsVideoWorks bool
	// CommitsHeldImports says a held import unit of the type is committed by hand, anyway or as a work named.
	CommitsHeldImports bool
	// PairsHeldImports says a held unit's files can be paired with a release's tracks before it is placed.
	PairsHeldImports bool
	// ScanHonoursExclusions says the type's scan leaves an excluded work's files out, so a work removed and excluded
	// can go although its files stay.
	ScanHonoursExclusions bool
	// ExtraFiles is what import brings along with the files it places, until a library says otherwise.
	ExtraFiles ExtraFilesDefault
	// GuessFloor is the least confidence "Commit anyway" takes a held unit's best guess at; 0 takes any.
	GuessFloor float64
	// Kinds are what a library of the type can be (TV: series, anime), picked when one is added; none for a type of one
	// kind. The first is the default.
	Kinds []LibraryKind
	// FileSettings are the File Management settings that mean something for the type; the rest of
	// File Management is the same for every type.
	FileSettings []FileSetting
	// ScanMonitor is what a scan monitors of a work it finds, as the library's settings offer it.
	ScanMonitor ScanMonitor
	// UnidentifiedRetry is the schedule that tries a library's unidentified files again, when the type has one.
	UnidentifiedRetry string
	// StashPhash says the type's servers know files by Stash's phash: the probe sweep takes it of each file left waiting.
	StashPhash bool
	// SearchesLibrary says every wanted work of a library can be searched at once (Lidarr's "Search all").
	SearchesLibrary bool
	// CoverSources says the type's covers follow the cover source order of the metadata settings.
	CoverSources bool
	// GenreTree is the genre tree the type's tags are mapped onto; types sharing one (TV, movies) share its tags.
	GenreTree GenreTree
}

// GenreTree is a shipped genre tree; Version rises when the tree changes, so it is applied again.
type GenreTree struct {
	Key     string
	Label   string
	Version int64
	Tags    []GenreTreeTag
}

// GenreTreeTag is one genre of a genre tree, with the names providers give it.
type GenreTreeTag struct {
	Name     string
	Aliases  []string
	Children []GenreTreeTag
}

// FileSettingKey names a File Management setting whose meaning depends on the media type.
type FileSettingKey string

// The File Management settings a type declares; one it leaves out is not offered for its libraries.
const (
	FileCreateEmptyLeadFolders FileSettingKey = "create_empty_artist_folders"
	FileDeleteEmptyFolders     FileSettingKey = "delete_empty_folders"
	FileUnmonitorDeleted       FileSettingKey = "unmonitor_deleted"
	FileMergeLeadAliases       FileSettingKey = "merge_artist_aliases"
	FileRescanAfterRefresh     FileSettingKey = "rescan_after_refresh"
	FileChangeFileDate         FileSettingKey = "change_file_date"
	FileImportExtraFiles       FileSettingKey = "import_extra_files"
	FileExtraFileExtensions    FileSettingKey = "extra_file_extensions"
	FileMediaServerFiles       FileSettingKey = "media_server_files"
	FileMonitorNewGroups       FileSettingKey = "monitor_new_seasons"
	FileSharedFileFallback     FileSettingKey = "shared_file_fallback"
	FileEpisodeTitleRequired   FileSettingKey = "episode_title_required"
	FileDateType               FileSettingKey = "date_type"
	FileEditionSatisfies       FileSettingKey = "edition_satisfies_issues"
	FileReaderFiles            FileSettingKey = "reader_files"
	FileLyrics                 FileSettingKey = "lyrics"
)

// FileSetting is one File Management setting a type offers; the web interface's catalogue words it.
type FileSetting struct {
	Key FileSettingKey
	// Text is the catalogue key prefix of the setting's words: <Text>.name, <Text>.help and <Text>.option.<option>.
	Text    string
	Options []string
	// NewLibraryDefault is the value a library created from now on starts with ("on" for a switch, a choice's key otherwise); empty keeps the setting's own default.
	NewLibraryDefault string
}

// ScanSetting names the library setting a type's scan reads to monitor what it finds.
type ScanSetting string

// The two settings a scan's monitoring is read from.
const (
	ScanMonitorDiscovered ScanSetting = "monitor_discovered"
	ScanMonitorParts      ScanSetting = "tv_monitor"
)

// ScanMonitor is the setting a type's scan reads and the values the type offers of it.
type ScanMonitor struct {
	Setting ScanSetting
	// Text is the catalogue key prefix of its words: <Text>.name and <Text>.option.<option>.
	Text    string
	Options []string
}

// LibraryKind is one kind of library of a media type, with the defaults a library of it starts with. The type itself
// gives the kind any further meaning (TV: an anime library's series are anime).
type LibraryKind struct {
	Key, Label, Help string
	// Adult marks a kind whose works are adult content, which the interface treats as it treats the adult type.
	Adult bool
	// Part, Work and Organisation are what a library of the kind calls them when they differ from the type's; the zero Term follows the type.
	Part, Work, Organisation Term
	// QualityProfiles name the shipped profiles the library accepts, best first; one not found is left out.
	QualityProfiles []string
	// Language is the language profile it starts with, found by name or created; nil starts with none.
	Language *settings.LanguageProfile
	// Rules suggest a library of the kind for a new work until the library states its own (plan 10-libraries L5).
	Rules []settings.LibraryRule
	// TargetLabel is the shipped target a library of the kind starts with, when it is not the type's.
	TargetLabel string
	// MetadataSources is the provider order a library of the kind starts with, when it is not the type's.
	MetadataSources []string `json:"-"`
	// Unsearched marks a kind whose works are never wanted, searched for or grabbed: what it holds is only ever read from disk.
	Unsearched bool
	// NoDefaultLanguages marks a kind whose works are translated into the reader's language, so its original language recommends nothing.
	NoDefaultLanguages bool
}

// GenreRules suggest a library of a kind for a work filed under any of the genres.
func GenreRules(genres ...string) []settings.LibraryRule {
	rules := make([]settings.LibraryRule, len(genres))
	for i, genre := range genres {
		rules[i] = settings.LibraryRule{Conditions: []settings.RuleCondition{{Field: settings.RuleGenre, Value: genre}}}
	}
	return rules
}

// ExtraFilesDefault is a media type's "Import Extra Files" for a library that has not chosen.
type ExtraFilesDefault struct {
	Import     bool
	Extensions []string
}

// ImageShape is the shape of an entity's picture.
type ImageShape string

// WantedGrain is the level a type's Wanted lists.
type WantedGrain string

// The grains Wanted lists at; the zero value is works.
const (
	WantedParts WantedGrain = "part"
)

// The shapes of a work's picture.
const (
	ImageCover  ImageShape = "cover"
	ImagePoster ImageShape = "poster"
)

// Adding is the capability of a media type whose works a person looks up at its sources and adds to a library.
type Adding interface {
	LookupWorks(ctx context.Context, lookup AddLookup) ([]AddCandidate, error)
	AddWork(ctx context.Context, request AddRequest) (AddResult, error)
}

// AddLookup is one search of a type's sources for something to add, of one of its AddKinds.
type AddLookup struct {
	CategoryID  int64
	Kind, Query string
	Limit       int
	// CatalogueLinks also reads an address of another catalogue than the type's own source.
	CatalogueLinks bool
}

// AddCandidate is one thing a lookup found.
type AddCandidate struct {
	Kind, Provider, ExternalID, Title string
	// Subtitle tells candidates apart: an album's artist, an artist's disambiguation, a series' network.
	Subtitle, Overview, PosterURL, Status string
	Year                                  int64
	// LibraryID is the work or person already held for it, 0 when it is new.
	LibraryID int64
	// Refusal is a stable code for why the library would refuse to add it (RefusalSpokenWord); empty when it would not.
	Refusal string
	// Traits are what the source says that decides which library it belongs in.
	Traits Traits
}

// Traits are the facts a library's rules read to suggest it for a work (plan 10-libraries L5): its genres as the
// source names them, original language and countries as ISO codes, whether AniList knows it, its certification.
type Traits struct {
	Genres           []string
	OriginalLanguage string
	OriginCountries  []string
	AniList          bool
	Rating           string
}

// Describing is the capability of a media type that can describe something its library lacks, as its provider holds
// it: the same facts, people and parts the library's own item page shows for a held work.
type Describing interface {
	DescribeWork(ctx context.Context, request DescribeRequest) (WorkPreview, error)
}

// DescribeRequest names one thing a lookup found.
type DescribeRequest struct {
	CategoryID                 int64
	Kind, Provider, ExternalID string
}

// WorkPreview is a work as its providers describe it, before the library holds it. Facts carry a stable key the
// interface words; nothing here is a formatted sentence.
type WorkPreview struct {
	Title, Subtitle, Tagline, Overview, PosterURL, Status string
	Year                                                  int64
	Genres                                                []string
	Facts                                                 []PreviewFact
	Ratings                                               []PreviewRating
	People                                                []PreviewPerson
	// Groups are the parts of the work in the type's own grouping: a series' seasons, an album's discs.
	Groups []PreviewGroup
}

// Keys of PreviewFact, each worded by the interface.
const (
	FactNetwork       = "network"
	FactStudio        = "studio"
	FactRuntimeMin    = "runtime_min"
	FactCertification = "certification"
	FactLanguage      = "language"
	FactFirstAired    = "first_aired"
	FactReleased      = "released"
	FactPublisher     = "publisher"
	FactAuthor        = "author"
	FactCollection    = "collection"
	FactWebsite       = "website"
)

// PreviewFact is one labelled value; Key is one of the Fact constants.
type PreviewFact struct{ Key, Value string }

// PreviewRating is one provider's score on a ten-point scale.
type PreviewRating struct {
	Provider string
	Score    float64
	Votes    int64
}

// PreviewPerson is one cast or crew member; Role is the credit's vocabulary (actor, director, writer ...).
type PreviewPerson struct{ Name, Role, Character, ImageURL string }

// PreviewGroup is one group of parts; Number is the group's own number (a season's, a disc's).
type PreviewGroup struct {
	Number int
	Title  string
	Parts  []PreviewPart
}

// PreviewPart is one part of a group; Number is as the type writes it ("5", "1.2").
type PreviewPart struct {
	Number, Title, Date string
	DurationSec         int
}

// AddRequest is one add a person asked for.
type AddRequest struct {
	CategoryID, UserID         int64
	Kind, Provider, ExternalID string
	Monitored                  bool
	// Option is one of the type's monitor options, empty for its default; Specials adds its specials group.
	Option    string
	Specials  bool
	ProfileID *int64
	Search    bool
	// RootFolderID is the root the person wants the work's files under; types that place by affinity record it.
	RootFolderID *int64
	// Choices are the type's own add-form answers by key ("minimum_availability" for a movie); unknown keys are ignored.
	Choices map[string]string
	// Fallback is what the caller already knows of the work, stored when no metadata source answers; nil refuses then.
	Fallback *Fallback
}

// Fallback names a work from another app's own record (an *Arr import), with its other ids by provider.
type Fallback struct {
	Title string
	Year  int
	// Author is the writer of a book or the artist of a record, when the other app names one.
	Author      string
	ExternalIDs map[string]string
}

// AddResult is what an add stored.
type AddResult struct {
	Kind             string
	WorkID, PersonID int64
	// Searching says the type started looking for what was added; false leaves a search of the work to the caller.
	Searching bool
	// Created says the add made the work, false that the library already held it.
	Created bool
}

// Refreshing is the capability of a media type whose works are read again from their sources on request.
type Refreshing interface {
	// RefreshWork reads one work again; duplicate when a refresh of it was already on its way.
	RefreshWork(ctx context.Context, workID int64) (duplicate bool, err error)
}

// Rematching is the capability of a media type that moves a work's files onto the work a person says they are.
type Rematching interface {
	// Rematch reads the named work first, so a failed lookup changes nothing, and answers its id.
	Rematch(ctx context.Context, categoryID, workID int64, placement Placement) (int64, error)
}

// Merging is the capability of a media type that places files again on a work that took another's over.
type Merging interface {
	// AfterMerge places the files the kept work took over on its own parts.
	AfterMerge(ctx context.Context, keepID int64) error
}

// Deduplicating is the capability of a media type whose works are compared for being listed twice by its sources: which
// facts tell two of them apart and which bring them together.
type Deduplicating interface {
	DuplicatePolicy() samework.Policy
}

// Detailing is the capability of a media type whose works can be held without the facts that tell two of one title
// apart: it reads them from the work's own record before the two are judged.
type Detailing interface {
	// ReadDetails stores what the source states of the work; one with nothing to ask is no error.
	ReadDetails(ctx context.Context, workID int64) error
}

// Renumbering is the capability of a media type whose works can be numbered by another of their sources' lists (a
// series by TheTVDB's DVD or absolute order): the parts move, keeping their files and history.
type Renumbering interface {
	// NumberingChoices answers the lists the work can be numbered by and the one it is.
	NumberingChoices(ctx context.Context, workID int64) (choices []Choice, current string, err error)
	// PlanNumbering answers what numbering by basis would change; ApplyNumbering does it.
	PlanNumbering(ctx context.Context, workID int64, basis string) (NumberingPlan, error)
	ApplyNumbering(ctx context.Context, workID int64, basis string) (NumberingPlan, error)
	// NamingAfter names the work's files as they would be after numbering by basis, so renames can be previewed first.
	NamingAfter(ctx context.Context, workID int64, basis string) (Renaming, error)
}

// ReleaseClaim is one thing a release name says about itself, under a stable key the interface words.
type ReleaseClaim struct{ Key, Value string }

// RecognisingReleases is the capability of a media type that reads the quality a release name claims, so a search list
// can show what Solarr recognised before anything is downloaded.
type RecognisingReleases interface {
	RecogniseRelease(title string) []ReleaseClaim
}

// Franchising is the capability of a media type whose provider groups works into franchises (a movie's collection, a
// series with its spin-offs): what the library lacks of one, its picture, and following it. Hand-made collections need none.
type Franchising interface {
	// MissingFranchiseMembers lists the works the provider says belong to the franchise that the library lacks. Empty
	// means none are lacked; nil without an error means no provider was asked, so the stored count stays.
	MissingFranchiseMembers(ctx context.Context, categoryID, franchiseID int64) ([]FranchiseMember, error)
	// FranchiseFacts answers what the provider says of each franchise it knows, by franchise id.
	FranchiseFacts(ctx context.Context, franchises []FranchiseRef) map[int64]FranchiseFact
	// MonitorFranchise follows or stops following a franchise; following adds the works of it the library lacks, and
	// answers how many were added.
	MonitorFranchise(ctx context.Context, categoryID, franchiseID int64, monitored bool) (added int, err error)
}

type addBudgetKey struct{}

// WithAddBudget limits how many works one franchise call may add; the rest are found missing again on the next call.
func WithAddBudget(ctx context.Context, works int) context.Context {
	return context.WithValue(ctx, addBudgetKey{}, works)
}

// AddBudgetReached says a call that has added this many works under WithAddBudget has used its allowance.
func AddBudgetReached(ctx context.Context, added int) bool {
	budget, limited := ctx.Value(addBudgetKey{}).(int)
	return limited && added >= budget
}

// FranchiseName is another name of a franchise.
type FranchiseName struct{ Name, Language string }

// FranchiseFact is what a provider says of a franchise: its picture and how many works it has.
type FranchiseFact struct {
	PosterURL string
	Total     int
	// Names are the franchise's other names, as NameSource gives them.
	Names      []FranchiseName
	NameSource string
	// Failed says the provider could not be asked, as opposed to answering with nothing; it is asked again soon.
	Failed bool
}

// FranchiseRef names a franchise to a provider: its id here and its id there.
type FranchiseRef struct {
	ID         int64
	ExternalID string
}

// FranchiseMember is a work of a franchise: the library's own, or one it lacks, which is a request away.
type FranchiseMember struct {
	// WorkID is the library's work, 0 for one the library lacks (add it by Provider and ExternalID).
	WorkID     int64
	Title      string
	Year       int
	Monitored  bool
	HasFile    bool
	Provider   string
	ExternalID string
	PosterURL  string
}

// ErrNoFranchise is an id that names no franchise.
var ErrNoFranchise = Refusal("media: no such franchise")

// ErrNoNumbering is a work whose sources offer no other list; ErrUnknownNumbering a basis the work does not have.
var (
	ErrNoNumbering      = Refusal("media: the work has no other numbering")
	ErrNumberingBlocked = Refusal("media: that list has no place for an episode that has a file, and gives its place away")
	ErrUnknownNumbering = Refusal("media: the work has no such numbering")
)

// NumberingPlan is what a renumbering moves.
type NumberingPlan struct {
	Moves []NumberingMove
	// SetAside are parts the new list has no place for whose place it gives to another: kept with their files,
	// in no group.
	SetAside []NumberingMove
	// Unmatched are parts the new list could not be told to hold, Doubtful moves matched on weak evidence, and Blocked
	// unmatched parts with files whose place another takes: nothing is renumbered while there is one.
	Unmatched, Doubtful, Blocked []NumberingMove
	Unchanged                    int
	// New counts places of the new list no part held.
	New int
}

// NumberingMove is one part moving, as a person reads its places ("S01E05").
type NumberingMove struct {
	Title, From, To string
	HasFile         bool
}

// ImageOption is one picture a provider offers for a work or a person.
type ImageOption struct {
	URL, ThumbURL, Source, Label string
}

// ErrImageNotOffered is a pick of an address no provider listed.
var ErrImageNotOffered = Refusal("media: that image is not one the providers offer")

// Picturing is the capability of a media type whose work picture is chosen from what its providers hold.
type Picturing interface {
	WorkPictures(ctx context.Context, workID int64) ([]ImageOption, error)
	// PickWorkPicture keeps imageURL, one of WorkPictures, over later refreshes; ErrImageNotOffered otherwise.
	PickWorkPicture(ctx context.Context, workID int64, imageURL string) error
}

// Placement is a person's answer to "what is this file": a work by a provider's id and, for a type with groups, the
// group and parts it holds when its name does not say (no parts: read them from the name).
type Placement struct {
	Provider, ExternalID string
	// Seen is what the suggestion the person picked said of itself.
	Seen  model.Seen
	Group int
	Parts []int
}

// PlacingFiles is the capability of a media type whose library files nothing identified are placed by a person.
type PlacingFiles interface {
	// PlaceFile places one waiting file of the library, and with wholeFolder those waiting beside it; it answers the
	// work and how many files were placed.
	PlaceFile(ctx context.Context, categoryID, mediaObjectID int64, placement Placement, wholeFolder bool) (workID, placed int64, err error)
}

// Pass is one of the periodic passes that keep metadata current; each is one schedule for every media type.
type Pass string

// The passes: works read again from their sources, people read again, pictures fetched into the cache.
const (
	PassWorks    Pass = "works"
	PassPeople   Pass = "people"
	PassPictures Pass = "pictures"
)

// Enriching is the capability of a media type that keeps its metadata current by periodic passes.
type Enriching interface {
	// StartPass queues the type's pass; started is false for a pass the type does not have. manual is a person's "Run now".
	StartPass(ctx context.Context, pass Pass, manual bool) (started, duplicate bool, err error)
}

// PassStart queues one pass and says whether one was already on its way.
type PassStart func(ctx context.Context, manual bool) (duplicate bool, err error)

// Passes is a module's periodic passes, embedded to implement Enriching; a nil one is a pass the type does not have.
type Passes struct {
	WorksPass, PeoplePass, PicturesPass PassStart
}

// StartPass implements Enriching.
func (p Passes) StartPass(ctx context.Context, pass Pass, manual bool) (started, duplicate bool, err error) {
	start := map[Pass]PassStart{PassWorks: p.WorksPass, PassPeople: p.PeoplePass, PassPictures: p.PicturesPass}[pass]
	if start == nil {
		return false, false, nil
	}
	duplicate, err = start(ctx, manual)
	return true, duplicate, err
}

// ErrSourceUnavailable reports an add or lookup whose metadata providers could not answer.
var ErrSourceUnavailable = Refusal("media: the metadata sources are not available")

// ErrNoPlacement is no root folder in the category qualifies, so an import unit stays decided but unplaced for a retry.
var ErrNoPlacement = placer.ErrNoRoot

// ErrBlockedContent is a quick hash matched blocked_content; the message starts with model.ReasonBlockedContent so callers can record the reason.
var ErrBlockedContent = placer.ErrBlockedContent

// ErrUnsupportedProvider is a manual resolve naming a provider the media type cannot read.
var ErrUnsupportedProvider = Refusal("media: unsupported provider for manual resolve")

// ErrNotAWorkID is a named work whose id is not one of the media type's sources.
var ErrNotAWorkID = Refusal("media: that is not a work id")

// ErrInvalidAdd reports an add or lookup the type cannot take: an id it does not know, a monitor option it lacks.
var ErrInvalidAdd = Refusal("media: that cannot be added")

// RefusalSpokenWord marks a candidate that is an audio drama or audiobook.
const RefusalSpokenWord = "spoken_word"

// ErrSpokenWord is an add of an audio drama or audiobook to a music library; it is also an invalid add.
var ErrSpokenWord = fmt.Errorf("%w: it is spoken word, not music", ErrInvalidAdd)

// ErrUnknownCandidate reports an id to add that no metadata source knows, or one not shaped like the source's ids.
var ErrUnknownCandidate = Refusal("media: no metadata source knows that id")

// ErrQueryTooShort reports a lookup with too little to search by.
var ErrQueryTooShort = Refusal("media: the search is too short")

// ErrNotWired reports a capability whose module was built without what it needs.
var ErrNotWired = Refusal("media: not wired in this build")

// Narrating is the capability of a media type whose works are read aloud: who reads the recordings there are.
type Narrating interface {
	// HasNarrators is false for a format of the type that nobody reads.
	HasNarrators() bool
	Narration(ctx context.Context, categoryID, workID int64) (Narration, error)
}

// Narration is a work's readers: who is wanted, who reads the held files, and the recordings there are.
type Narration struct {
	Preferred, Held []string
	Readings        []Reading
}

// Reading is one recording on sale.
type Reading struct {
	ID, Title, Language string
	Narrators           []string
	RuntimeMin          int
	Abridged, Synthetic bool
}

// ReleaseFiltering is the capability of a media type whose works carry their own release filters (required, denied and
// preferred words, allowed and denied groups) that its search and RSS judge hold every release against.
type ReleaseFiltering interface {
	FiltersReleases()
}

// PartCoverage is the capability of a media type whose held parts can stand for other parts (a collected edition for the
// issues it collects): a person edits what a part covers.
type PartCoverage interface {
	CoversParts()
}

// FilePreviewing is the capability of a media type whose file setting can say, before it is switched on, how many files
// it would write.
type FilePreviewing interface {
	// PreviewableSettings are the settings whose options PreviewFileSetting counts.
	PreviewableSettings() []FileSettingKey
	// PreviewFileSetting counts the files the library would write with the setting at option, writing none.
	PreviewFileSetting(ctx context.Context, categoryID int64, key FileSettingKey, option string) (int, error)
}

// Numbering is the capability of a media type that places a part for a reader: a heading within its group, and
// the number it is shown with ("Disc 2", "3"; "", "7").
type Numbering interface {
	PartPosition(ref string) (section, number string)
}

// Module is one media type. Its behaviour is in the capability interfaces it also implements.
type Module interface {
	Descriptor() Descriptor
}

// NamingExample is one rendered sample path of a naming profile.
type NamingExample struct {
	Label string
	Path  string
}

// Naming is the capability of a media type that renders library paths from templates.
type Naming interface {
	NamingScheme() naming.Scheme
	DefaultNamingProfile() settings.NamingProfile
	ValidateNaming(profile settings.NamingProfile) error
	NamingExamples(profile settings.NamingProfile) []NamingExample
}

// Scanning is the capability of a media type whose libraries are swept on disk.
type Scanning interface {
	ScanSweep() scan.Sweep
}

// Identifying is the capability of a media type that says which of its works a unit of files is (plan/09 section 11):
// the one match its import and its library scan share, the scan asking it in place.
type Identifying interface {
	batch.Matcher
}

// Hunting is the capability of a media type whose wanted items are searched for without being asked.
type Hunting interface {
	// HuntSearch searches for one wanted item the hunt chose and sends the best release.
	HuntSearch(ctx context.Context, itemID int64) (plan.Outcome, error)
}

// Labelling is the capability of a media type that names what a release holds within a wanted item.
type Labelling interface {
	// ReleaseLabel is the part of an item a release covers, for a queue or history row: "S03E10", a season, a date.
	ReleaseLabel(releaseTitle, itemRef string, now time.Time) string
}

// LeadRole answers the role a work of this type is listed under, and whether the type has one.
func (d Descriptor) LeadRole() (string, bool) {
	for _, role := range d.Roles {
		if role.Lead {
			return role.Key, true
		}
	}
	return "", false
}

// Renaming is the capability of a media type whose library's files can be renamed to its naming formats: the type
// names one work's files, renamejob.Engine does everything else the same for every type.
type Renaming interface {
	renamejob.Namer
}

// Rating is the capability of a media type whose works carry certifications a library's maximum rating limits.
type Rating interface {
	// RatingAge answers the youngest age a certification admits; false when the type cannot read it.
	RatingAge(rating string) (int64, bool)
}

// Feeding is the capability of a media type whose wanted items are also filled from the indexers' feeds.
type Feeding interface {
	rss.Feed
}

// Upgrading is the capability of a media type whose owned files are checked against their library's cutoff.
type Upgrading interface {
	cutoff.Check
}

// GapCounting is the capability of a media type whose parts are owed one by one (episodes): the statistics count the
// monitored ones still without a file. SpecialsPattern is a SQL LIKE pattern over part refs that never count.
type GapCounting interface {
	GapCounting() (mediaType, specialsPattern string)
}

// LibrarySettings is the capability of a media type with settings of its own per library; each key is registered at start.
type LibrarySettings interface {
	LibrarySettings() []settings.LibrarySettingDef
}

// PlacedByPart is the capability of a media type whose file, once attached to a part (an episode), is identified: the
// unidentified queue never holds it. An album's files are attached too and still await identification, so it has none.
type PlacedByPart interface {
	PlacedByPart() (mediaType string)
}

// Follow is one follow of a person or organisation in a library of this media type, as a module reads it.
type Follow struct {
	SubjectType string
	SubjectID   int64
	CategoryID  int64
	// Roles limits a person's follow to these roles; empty is any.
	Roles         []string
	FiltersJSON   string
	BackCatalogue bool
	// CatalogueSince limits releases a type's main source lacks to ones from about then on; zero takes every one.
	CatalogueSince int64
	// Preview is a look at what a follow would add: nothing may be changed by it.
	Preview bool
	// CreatedAt is when the follow was made, Unix seconds: what counts as new for it.
	CreatedAt int64
}

// FollowCandidate is one work a follow would add, as the providers know it.
type FollowCandidate struct {
	// Provider and ExternalID name the work at the provider, which is also what an exclusion is kept by.
	Provider   string
	ExternalID string
	// Also are the work's further provider ids, by provider.
	Also      map[string]string
	Title     string
	Year      int64
	PosterURL string
	// Role is what the person did on it; empty for an organisation.
	Role string
	// Traits are what the source says of the work, which a library of one kind admits by; nil leaves it unjudged.
	Traits *Traits
	// Held is set when the library already has the work, monitored or not.
	Held bool
	// Unmonitored asks for the work to be kept as catalog only: listed, not wanted.
	Unmonitored bool
	// Lane is the section of the media type the work belongs to, when it is not the follow's own library's; empty is the default section.
	Lane string
}

// Following is the capability of a media type whose works can be added by following a person or organisation.
type Following interface {
	// FollowCandidates lists the subject's works the follow admits, newest first, with what the library holds marked.
	FollowCandidates(ctx context.Context, follow Follow) ([]FollowCandidate, error)
	// AddFollowed adds one candidate to the follow's library. Additive only: a held work is left as it is (Invariant 71).
	AddFollowed(ctx context.Context, follow Follow, candidate FollowCandidate) error
	// FollowLimit bounds what one run adds for one follow; 0 is no bound.
	FollowLimit(follow Follow) int
}

// Monitoring is the capability of a media type with monitor options: one applied to a work of a library.
type Monitoring interface {
	// ApplyMonitorOption sets which of the work's parts are monitored; withSpecials adds the specials group.
	ApplyMonitorOption(ctx context.Context, categoryID, workID int64, option string, withSpecials bool) error
}

// ErrUnknownMonitorOption reports a monitor option the work's media type does not have.
var ErrUnknownMonitorOption = Refusal("media: unknown monitor option")

// Searching is the capability of a media type whose wanted items a person searches for and grabs by hand.
type Searching interface {
	// SearchWanted searches one wanted item and records what it decided; nothing is sent.
	SearchWanted(ctx context.Context, search WantedSearch) (judge.Result, error)
	// GrabWanted searches one wanted item and sends its best accepted release, unless a download is on its way.
	GrabWanted(ctx context.Context, search WantedSearch) (judge.Result, dispatch.Best, error)
}

// WantedSearch is one search a person asked for.
type WantedSearch struct {
	ItemID int64
	// Part narrows the search to one part of the item, by its ref; empty searches what the item is missing.
	Part string
	// Terms replace the work's own words, keyed by the type's SearchTerms.
	Terms map[string]string
}

// ErrNoIndexers reports a search with no enabled indexer to ask.
var ErrNoIndexers = Refusal("media: no indexer is enabled")

// ConnsFor chooses the indexers of a search a person asked for: SearchConns or GrabConns.
type ConnsFor func(ctx context.Context, name string, conns func(context.Context) ([]judge.Conn, error)) ([]judge.Conn, error)

// SearchConns answers the indexers a search a person asked for may ask; ErrNoIndexers when none is enabled.
func SearchConns(ctx context.Context, name string, conns func(context.Context) ([]judge.Conn, error)) ([]judge.Conn, error) {
	found, err := conns(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: search: indexers: %w", name, err)
	}
	if len(found) == 0 {
		return nil, ErrNoIndexers
	}
	return found, nil
}

// GrabConns are the indexers a grab a person asked for may ask. None is no error yet: a paired instance may have the item.
func GrabConns(ctx context.Context, name string, conns func(context.Context) ([]judge.Conn, error)) ([]judge.Conn, error) {
	found, err := SearchConns(ctx, name, conns)
	if errors.Is(err, ErrNoIndexers) {
		return nil, nil
	}
	return found, err
}

// GrabRefusal is ErrNoIndexers for a grab that had no indexer to ask and was not on its way in another manner.
func GrabRefusal(conns []judge.Conn, best dispatch.Best) error {
	if len(conns) == 0 && !best.PeerWait && !best.AlreadyInFlight {
		return ErrNoIndexers
	}
	return nil
}

// ErrInvalidTerms reports search terms the type cannot search with.
var ErrInvalidTerms = Refusal("media: invalid search terms")

// ErrWholeItemOnly reports a part search of a type that searches whole items, as Lidarr searches whole albums.
var ErrWholeItemOnly = Refusal("media: only a whole item is searched")

// Grouping is the capability of a media type whose works hold their parts in groups (a series' seasons).
type Grouping interface {
	// GroupLabel names a group by its ref, as a page heads it: "Season 3", "Specials".
	GroupLabel(ref string) string
}

// ErrNoFollowSource reports a follow whose provider is not set up yet: no key stored, or no id to follow by.
var ErrNoFollowSource = Refusal("media: the provider a follow needs is not available")

// FollowSearching is the capability of a following media type that can search for what a follow just added.
type FollowSearching interface {
	SearchFollowed(ctx context.Context, follow Follow) error
}

// KnownFor is one work a provider credits a person with, and the library's own work for it when it holds one.
type KnownFor struct {
	Provider   string
	ExternalID string
	// Kind is the provider's word for the work: "tv", "movie", "album".
	Kind      string
	Title     string
	Year      int64
	PosterURL string
	// Role is the character played or the job done.
	Role string
	// WorkID is the library's work, 0 when the library does not hold it.
	WorkID int64
	// AddType is the media type whose library adds it when that is not Kind: an album goes to a music library.
	AddType Key
	// Lane is the section of the library the work belongs to, for a type that has more than one; empty otherwise.
	Lane string
}

// OrganisationProfiling is the capability of a media type whose providers list a studio's, label's or publisher's titles.
type OrganisationProfiling interface {
	// OrganisationKnownFor lists the organisation's works at the providers, newest first, held ones carrying their work.
	OrganisationKnownFor(ctx context.Context, organisationID, categoryID int64) ([]KnownFor, error)
}

// Profiling is the capability of a media type whose providers know more of a person than its libraries hold.
type Profiling interface {
	// KnownFor lists the person's works at the providers, newest first, held ones marked for the library; it may keep
	// what the providers add to the person (dates, biography, the Wikidata bridge).
	KnownFor(ctx context.Context, personID, categoryID int64) ([]KnownFor, error)
}

// JobRegistrar takes one job type with its handler.
type JobRegistrar func(definition jobs.Definition, handler jobs.Handler) error

// Health severities a module's check may carry; an error means something cannot work at all.
const (
	HealthError   = "error"
	HealthWarning = "warning"
)

// HealthCheck is one thing a media type finds wrong with the instance, as the health list shows it.
type HealthCheck struct {
	ID       string
	Severity string
	Message  string
	Link     string
	// Until is when a check that clears itself is next tried; nil for one that waits for a person.
	Until *time.Time
}

// Healthy is the capability of a media type that can say what its libraries lack: a provider key, a source that is down.
type Healthy interface {
	// HealthChecks answers its checks given how many libraries of the type exist; none when there are none.
	HealthChecks(libraries int) []HealthCheck
}

// JobRegistration is one job type a media type brings, with the handler that runs it.
type JobRegistration struct {
	Definition jobs.Definition
	Handler    jobs.Handler
}

// RegisterAll registers each of a module's job types with its handler.
func RegisterAll(register JobRegistrar, registrations []JobRegistration) error {
	for _, registration := range registrations {
		if err := register(registration.Definition, registration.Handler); err != nil {
			return err
		}
	}
	return nil
}

// Jobs is the capability of a media type that brings job types of its own.
type Jobs interface {
	RegisterJobs(register JobRegistrar) error
}

// PlacementSubject is what a type's placement affinity key is drawn from.
type PlacementSubject struct {
	Title string
	Year  int64
	// Lead is the name of the work's lead person, empty when it has none.
	Lead string
}

// KeeperFile is one stored copy of a recording, as far as its quality goes.
type KeeperFile struct {
	AudioCodec  string
	Container   string
	Lossless    bool
	BitrateKbps int64
	BitDepth    int64
	SampleRate  int64
	// Path names the file; its ending is the extension a profile may rank.
	Path string
}

// DuplicateKeeping is the capability of a media type that says which of several copies of one thing to keep.
type DuplicateKeeping interface {
	// ChooseKeeper answers the index of the copy to keep and why, in words a person can check; -1 when there is none.
	ChooseKeeper(snapshot *settings.Snapshot, categoryID int64, files []KeeperFile) (keeper int, reason string)
}

// AffinityKeyer is the capability of a media type that keeps the works of one group on one root folder.
type AffinityKeyer interface {
	// PlacementKey is the key the subject places under, empty when it has none and so no affinity applies.
	PlacementKey(subject PlacementSubject) string
}

// Registry holds the media types compiled into the binary, in registration order.
type Registry struct {
	modules map[Key]Module
	order   []Key
	health  *moduleHealth
}

// NewRegistry registers every module; a missing or repeated key is a wiring fault.
func NewRegistry(modules ...Module) (*Registry, error) {
	registry := &Registry{modules: make(map[Key]Module, len(modules))}
	for _, module := range modules {
		key := module.Descriptor().Key
		if key == "" {
			return nil, fmt.Errorf("media: a module declares no key")
		}
		if _, exists := registry.modules[key]; exists {
			return nil, fmt.Errorf("media: %s is registered twice", key)
		}
		for _, facet := range module.Descriptor().Facets {
			if err := checkFacet(facet); err != nil {
				return nil, fmt.Errorf("media: %s: %w", key, err)
			}
		}
		registry.modules[key] = module
		registry.order = append(registry.order, key)
	}
	return registry, nil
}

// Module answers the media type registered under key as its descriptor only: a capability comes from Capability, which counts its calls.
func (r *Registry) Module(key Key) (Module, bool) {
	module, ok := r.modules[key]
	if !ok {
		return nil, false
	}
	return described{module.Descriptor()}, true
}

// described is a Module that offers nothing but its descriptor.
type described struct{ descriptor Descriptor }

// Descriptor implements Module.
func (d described) Descriptor() Descriptor { return d.descriptor }

// Known reports whether a media type has a module, so a library of it can do something.
func (r *Registry) Known(key Key) bool {
	_, ok := r.modules[key]
	return ok
}

// Descriptors lists every registered media type in registration order.
func (r *Registry) Descriptors() []Descriptor {
	out := make([]Descriptor, 0, len(r.order))
	for _, key := range r.order {
		out = append(out, r.modules[key].Descriptor())
	}
	return out
}

// Capability answers the registered module as T when it implements that capability.
func Capability[T any](r *Registry, key Key) (T, bool) {
	var none T
	module, ok := r.modules[key]
	if !ok {
		return none, false
	}
	capability, ok := module.(T)
	if !ok {
		return none, false
	}
	return observed(observer{r, key}, capability), true
}

// IdentifyRetryKey is the one schedule that asks again about the files of every type but TV that waited for review.
const IdentifyRetryKey = "identify_retry"

// RecordConsuming is the capability of a media type that can merge a declarative provider's generic record: core asks the
// module, a definition naming a type without it is refused.
type RecordConsuming interface {
	ConsumesRecords() bool
}

// WeeklyReleasing is the capability of a media type whose source lists what comes out in a week, held or not.
type WeeklyReleasing interface {
	// ReleasesOfWeek lists the ISO week's releases for the library; ErrSourceBusy when the source may not be asked now.
	ReleasesOfWeek(ctx context.Context, categoryID int64, year, week int) (ReleaseWeek, error)
}

// ErrSourceBusy reports a source that may not be asked again yet.
var ErrSourceBusy = Refusal("media: the source may not be asked again yet")

// ReleaseWeek is a week's releases and where they come from.
type ReleaseWeek struct {
	Source string
	Items  []ReleasedItem
}

// ReleasedItem is one release: what to add it by, and what the library already has of it.
type ReleasedItem struct {
	// Publisher groups the list; empty where the source states none.
	Publisher, Title, Number, Date, CoverURL string
	Kind, Provider, ExternalID               string
	// WorkID is the library's work of that id; SameName says it holds a work of the title under another id.
	WorkID   int64
	SameName bool
}
