package book

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/naming"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Module is one of the two book types as the media registry sees it. A zero value but its Format declares the type;
// Sweep makes it scannable.
type Module struct {
	// Identifying is the format's IDENTIFY, the one its import and its library scan ask.
	media.Identifying
	Format Format
	// Feeds are the recommendation feeds (Discover); nil leaves the format without them.
	Feeds media.Recommending
	// Registrations are the job types the format brings, with their handlers.
	Registrations []media.JobRegistration
	// Wiring is the add, pictures, refresh and hunt services.
	media.Wiring
	Sweep scan.Sweep
	// Feed is the format's part of the RSS sync.
	Feed
	// CutoffJob is the format's part of the cutoff check.
	CutoffJob
	// Searching is the format's part of a search a person asks for (Format.NewSearching).
	works.Searching
	// Files places a library file nothing identified; nil leaves such files to wait.
	Files media.PlacingFiles
	// Service applies a monitor option to a book a library holds.
	Service Service
	// Passes are the type's periodic metadata passes.
	media.Passes
	// Authors lists an author's other books on their page; nil leaves the page to the library's own.
	Authors *AuthorWorks
	// Follow adds an author's books to a library that follows them; nil leaves authors unfollowable.
	Follow *Following
	// Series lists and adds a series' missing books; nil leaves series collections to the books they hold.
	Series *SeriesBooks
	// Rename names a book's files for a rename; nil leaves books without one.
	Rename *RenameConfig
}

// MissingFranchiseMembers implements media.Franchising.
func (m Module) MissingFranchiseMembers(ctx context.Context, categoryID, franchiseID int64) ([]media.FranchiseMember, error) {
	if m.Series == nil {
		return nil, media.ErrNotWired
	}
	return m.Series.MissingFranchiseMembers(ctx, categoryID, franchiseID)
}

// FranchiseFacts implements media.Franchising.
func (m Module) FranchiseFacts(context.Context, []media.FranchiseRef) map[int64]media.FranchiseFact {
	return nil
}

// MonitorFranchise implements media.Franchising.
func (m Module) MonitorFranchise(ctx context.Context, categoryID, franchiseID int64, monitored bool) (int, error) {
	if m.Series == nil {
		return 0, media.ErrNotWired
	}
	return m.Series.MonitorFranchise(ctx, categoryID, franchiseID, monitored)
}

// FollowCandidates implements media.Following.
func (m Module) FollowCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	if m.Follow == nil {
		return nil, media.ErrNoFollowSource
	}
	return m.Follow.FollowCandidates(ctx, follow)
}

// AddFollowed implements media.Following.
func (m Module) AddFollowed(ctx context.Context, follow media.Follow, candidate media.FollowCandidate) error {
	if m.Follow == nil {
		return media.ErrNoFollowSource
	}
	return m.Follow.AddFollowed(ctx, follow, candidate)
}

// FollowLimit implements media.Following.
func (m Module) FollowLimit(follow media.Follow) int { return Following{}.FollowLimit(follow) }

// KnownFor implements media.Profiling.
func (m Module) KnownFor(ctx context.Context, personID, categoryID int64) ([]media.KnownFor, error) {
	if m.Authors == nil {
		return nil, nil
	}
	return m.Authors.KnownFor(ctx, personID, categoryID)
}

// NameFiles implements media.Renaming.
func (m Module) NameFiles(ctx context.Context, category settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	if m.Rename == nil {
		return nil, fmt.Errorf("book: rename is not wired")
	}
	return m.Rename.NameFiles(ctx, category, workID, files)
}

// ScanSweep implements media.Scanning.
func (m Module) ScanSweep() scan.Sweep { return m.Sweep }

// RegisterJobs implements media.Jobs.
func (m Module) RegisterJobs(register media.JobRegistrar) error {
	return media.RegisterAll(register, m.Registrations)
}

// NamingScheme implements media.Naming.
func (m Module) NamingScheme() naming.Scheme { return m.Format.NamingScheme() }

// DefaultNamingProfile implements media.Naming.
func (m Module) DefaultNamingProfile() settings.NamingProfile { return m.Format.DefaultNamingProfile() }

// ValidateNaming implements media.Naming.
func (m Module) ValidateNaming(profile settings.NamingProfile) error {
	return m.Format.ValidateNaming(profile)
}

// NamingExamples implements media.Naming.
func (m Module) NamingExamples(profile settings.NamingProfile) []media.NamingExample {
	return m.Format.NamingExamples(m.Format.NamingFor(&profile))
}

// FiltersReleases implements media.ReleaseFiltering: the book judge applies a book's release filters.
func (Module) FiltersReleases() {}

// ApplyMonitorOption implements media.Monitoring.
func (m Module) ApplyMonitorOption(ctx context.Context, _, workID int64, option string, _ bool) error {
	if !MonitorOption(option).Valid() {
		return fmt.Errorf("%w: %q", media.ErrUnknownMonitorOption, option)
	}
	return m.Service.ApplyMonitor(ctx, workID, MonitorOption(option))
}

// fileSettings are Readarr's Media Management settings as a book library has them.
func (f Format) fileSettings() []media.FileSetting {
	return []media.FileSetting{
		{Key: media.FileDeleteEmptyFolders, Text: "fileSetting." + f.MediaType + ".delete_empty_folders", NewLibraryDefault: "on"},
		{Key: media.FileUnmonitorDeleted, Text: "fileSetting." + f.MediaType + ".unmonitor_deleted"},
		{Key: media.FileImportExtraFiles, Text: "fileSetting." + f.MediaType + ".import_extra_files"},
		{Key: media.FileExtraFileExtensions, Text: "fileSetting." + f.MediaType + ".extra_file_extensions"},
		{Key: media.FileChangeFileDate, Text: "fileSetting." + f.MediaType + ".change_file_date", Options: []string{"none", "release_date"}},
	}
}

// PlacementKey implements media.AffinityKeyer.
func (m Module) PlacementKey(subject media.PlacementSubject) string {
	return PlacementKey(m.Format, subject.Title)
}

// DuplicatePolicy implements media.Deduplicating: the author makes two records of a title one book.
func (Module) DuplicatePolicy() samework.Policy {
	return samework.Policy{MakerIsIdentity: true}
}

// Descriptor implements media.Module.
func (m Module) Descriptor() media.Descriptor {
	format := m.Format
	roles := []media.Role{
		{Key: RoleAuthor, Label: "Author", Lead: true, Followable: true},
		{Key: RoleTranslator, Label: "Translator", Followable: true},
	}
	if format.ByFolder {
		roles = append(roles, media.Role{Key: RoleNarrator, Label: "Narrator", Followable: true})
	}
	vocabulary := media.Vocabulary{
		Work:         media.Term{One: format.One, Many: format.Many},
		LeadPeople:   media.Term{One: "Author", Many: "Authors"},
		Organisation: media.Term{One: "Publisher", Many: "Publishers"},
	}
	workImage := media.ImagePoster
	if format.ByFolder {
		// Audiobook and podcast covers are square, like an album's.
		workImage = media.ImageCover
		// The only audiobook works with parts are shows.
		vocabulary.Part, vocabulary.Group = media.Term{One: "Episode", Many: "Episodes"}, media.Term{One: "Season", Many: "Seasons"}
	}
	family, sources := "book", settings.DefaultBookSources
	providers := []string{settings.SourceWikidata, settings.BookSourceOpenLibrary, settings.BookSourceGoogleBooks, settings.BookSourceHardcover, settings.BookSourceArchive, settings.BookSourceFantLab, settings.BookSourceBookBrainz, settings.BookSourceDNB, settings.LocalSource("audiobookshelf"), settings.LocalSource("kavita"), settings.LocalSource("calibre")}
	if format.ByFolder {
		family, sources = "spoken", settings.DefaultAudiobookSources
		providers = []string{settings.SourceWikidata, settings.SourceMusicBrainz, settings.BookSourceOpenLibrary, settings.BookSourceGoogleBooks, settings.BookSourceAudible, settings.BookSourceHardcover, settings.BookSourceITunes, settings.BookSourceFantLab, settings.BookSourceDNB, settings.LocalSource("audiobookshelf")}
	}
	return media.Descriptor{
		FollowSubjects: []string{"person"}, FollowFamily: "book",
		// An e-book may carry scripts and old phone editions, so only what a desktop runs is refused.
		RefusedPayload:        []string{".exe", ".lnk", ".scr", ".bat", ".cmd", ".msi", ".com", ".pif", ".vbs", ".ps1"},
		TargetFamily:          family,
		MetadataSources:       sources,
		Providers:             providers,
		TakesSpokenRecordings: format.ByFolder,
		Key:                   media.Key(format.MediaType),
		Label:                 format.Label,
		NothingToPlace:        "this book is already in the library, or the folder holds no file of it",
		GenreTree:             GenreTree,
		Vocabulary:            vocabulary,
		Levels:                format.Levels(),
		Roles:                 roles,
		Facets:                format.facets(),
		MonitorOptions: []media.Choice{
			{Key: string(MonitorBook), Label: format.One + " only"},
			{Key: string(MonitorBookAndSeries), Label: format.One + " and series"},
			{Key: string(MonitorNone), Label: "None"},
		},
		WorkImage: workImage,
		AddKinds:  []media.Choice{{Key: format.MediaType, Label: format.Many}},
		AddIDs:    map[string][]media.AddID{format.MediaType: format.addIDs()},
		Kinds:     format.kinds(),
		// A held import folder is committed by hand, and a removed book's files are left out by the scan.
		CommitsHeldImports:    true,
		ScanHonoursExclusions: true,
		UnidentifiedRetry:     media.IdentifyRetryKey,
		ExtraFiles:            media.ExtraFilesDefault{Import: true, Extensions: []string{"opf", "jpg", "cue"}},
		GuessFloor:            GuessFloor,
		FileSettings:          format.fileSettings(),
		ScanMonitor:           media.ScanMonitor{Setting: media.ScanMonitorParts, Text: "scanMonitor." + format.MediaType, Options: []string{"existing", "none"}},
	}
}

var _ media.PlacingFiles = Module{}

// PlaceFile implements media.PlacingFiles.
func (m Module) PlaceFile(ctx context.Context, categoryID, mediaObjectID int64, placement media.Placement, wholeFolder bool) (int64, int64, error) {
	if m.Files == nil {
		return 0, 0, media.ErrNotWired
	}
	return m.Files.PlaceFile(ctx, categoryID, mediaObjectID, placement, wholeFolder)
}

var _ media.AffinityKeyer = Module{}

// RecommendationFeeds implements media.Recommending.
func (m Module) RecommendationFeeds(ctx context.Context, categoryID int64) ([]media.RecommendationFeed, map[media.RecommendationFeed]string) {
	if m.Feeds == nil {
		return nil, nil
	}
	return m.Feeds.RecommendationFeeds(ctx, categoryID)
}

// RowOptions implements media.RowOptioning through the module's feeds.
func (m Module) RowOptions(ctx context.Context, categoryID int64, field media.RowField, query, region string) ([]media.RowOption, error) {
	return media.RowOptionsOf(ctx, m.Feeds, categoryID, field, query, region)
}

// Recommend implements media.Recommending.
func (m Module) Recommend(ctx context.Context, query media.RecommendQuery) ([]media.Recommendation, bool, error) {
	if m.Feeds == nil {
		return nil, false, media.ErrNotWired
	}
	return m.Feeds.Recommend(ctx, query)
}

var (
	_ media.Numbering   = Module{}
	_ media.Grouping    = Module{}
	_ media.Identifying = Module{}
)

// PartPosition implements media.Numbering: a show's episode "s03:e0007.<hash>" is shown as 7; one with no number as none.
func (Module) PartPosition(ref string) (section, number string) {
	_, rest, found := strings.Cut(ref, ":e")
	if !found {
		return "", ref
	}
	digits, _, _ := strings.Cut(rest, ".")
	if value, err := strconv.Atoi(digits); err == nil && value > 0 {
		return "", strconv.Itoa(value)
	}
	return "", "-"
}

// GroupLabel implements media.Grouping: a show's "s03" is "Season 3", its "y2023" the year, "y0000" the undated.
func (Module) GroupLabel(ref string) string {
	if year, found := strings.CutPrefix(ref, "y"); found {
		if year == "0000" {
			return "Undated"
		}
		return year
	}
	if season, err := strconv.Atoi(strings.TrimPrefix(ref, "s")); err == nil && strings.HasPrefix(ref, "s") {
		return "Season " + strconv.Itoa(season)
	}
	return ref
}
