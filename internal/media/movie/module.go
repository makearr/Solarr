package movie

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/knownfor"
	"github.com/makearr/Solarr/internal/media/screen"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/naming"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Module is movies as the media registry sees it. The zero value declares the type; Sweep makes it scannable.
type Module struct {
	// Following is movies' part of a follow.
	Following
	// Feeds reads the library type's recommendation charts; nil recommends nothing.
	Feeds media.Recommending
	// TMDBConfigured says the owner has stored a TMDB key; nil leaves the missing-key note out.
	TMDBConfigured func() bool
	// Registrations are the job types movies bring, with their handlers.
	Registrations []media.JobRegistration
	// Wiring is the add, pictures, refresh and hunt services.
	media.Wiring
	Sweep scan.Sweep
	// Identifying is the type's IDENTIFY, the one its import and its library scan ask.
	media.Identifying
	// Feed is the movie module's part of the RSS sync.
	Feed
	// CutoffJob is the movie module's part of the cutoff check.
	CutoffJob
	// Searching is the movie module's part of a search a person asks for (NewSearching).
	works.Searching
	// Files places a library file nothing identified; nil leaves such files to wait.
	Files media.PlacingFiles
	// ServerFiles writes Jellyfin and Kodi files; nil leaves the job unregistered.
	ServerFiles *ServerFilesJob
	// Profiling is the movie module's part of a person's page.
	knownfor.Profiling
	// Franchise lists the library's franchises and follows them; nil leaves the level empty.
	Franchise media.Franchising
	// Service applies a monitor option to a movie a library holds.
	Service Service
	// Passes are the type's periodic metadata passes.
	media.Passes
	// Rename names a movie's files for a rename; nil leaves movies without one.
	Rename *RenameConfig
}

// RatingAge implements media.Rating.
func (Module) RatingAge(rating string) (int64, bool) { return screen.RatingAge(rating) }

// NameFiles implements media.Renaming.
func (m Module) NameFiles(ctx context.Context, category settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	if m.Rename == nil {
		return nil, fmt.Errorf("movie: rename is not wired")
	}
	return m.Rename.NameFiles(ctx, category, workID, files)
}

// ScanSweep implements media.Scanning.
func (m Module) ScanSweep() scan.Sweep { return m.Sweep }

// RegisterJobs implements media.Jobs.
func (m Module) RegisterJobs(register media.JobRegistrar) error {
	if err := media.RegisterAll(register, m.Registrations); err != nil {
		return err
	}
	if m.ServerFiles != nil {
		return register(ServerFilesDefinition, m.ServerFiles)
	}
	return nil
}

// HealthChecks implements media.Healthy: movies work without a TMDB key through Radarr's service, but less fully.
func (m Module) HealthChecks(libraries int) []media.HealthCheck {
	if libraries == 0 || m.TMDBConfigured == nil || m.TMDBConfigured() {
		return nil
	}
	return []media.HealthCheck{{
		ID: "movie_no_tmdb_key", Severity: media.HealthWarning,
		Message: "Movies work without a TMDB key through Radarr's metadata service, which can be slow or unavailable: add your free TMDB key under Metadata.",
		Link:    "/settings/metadata",
	}}
}

// NamingScheme implements media.Naming.
func (Module) NamingScheme() naming.Scheme { return NamingScheme }

// DefaultNamingProfile implements media.Naming.
func (Module) DefaultNamingProfile() settings.NamingProfile { return DefaultNamingProfile() }

// ValidateNaming implements media.Naming.
func (Module) ValidateNaming(profile settings.NamingProfile) error { return ValidateNaming(profile) }

// NamingExamples implements media.Naming.
func (Module) NamingExamples(profile settings.NamingProfile) []media.NamingExample {
	return NamingExamples(NamingFor(&profile))
}

// FiltersReleases implements media.ReleaseFiltering: the movie judge applies a movie's release filters.
func (Module) FiltersReleases() {}

// ApplyMonitorOption implements media.Monitoring.
func (m Module) ApplyMonitorOption(ctx context.Context, categoryID, workID int64, option string, _ bool) error {
	if !MonitorOption(option).Valid() {
		return fmt.Errorf("%w: %q", media.ErrUnknownMonitorOption, option)
	}
	return m.Service.ApplyMonitor(ctx, categoryID, workID, MonitorOption(option))
}

var monitorChoices = []media.Choice{
	{Key: string(MonitorMovieOnly), Label: "Movie only"},
	{Key: string(MonitorMovieAndCollection), Label: "Movie and collection"},
	{Key: string(MonitorNone), Label: "None"},
}

// fileSettings are Radarr's Media Management settings as a movie library has them, and the media server one.
var fileSettings = []media.FileSetting{
	{Key: media.FileDeleteEmptyFolders, Text: "fileSetting.movie.delete_empty_folders", NewLibraryDefault: "on"},
	{Key: media.FileUnmonitorDeleted, Text: "fileSetting.movie.unmonitor_deleted"},
	{Key: media.FileChangeFileDate, Text: "fileSetting.movie.change_file_date", Options: []string{"none", "release_date"}, NewLibraryDefault: "release_date"},
	{Key: media.FileImportExtraFiles, Text: "fileSetting.movie.import_extra_files"},
	{Key: media.FileExtraFileExtensions, Text: "fileSetting.movie.extra_file_extensions"},
	{Key: media.FileMediaServerFiles, Text: "fileSetting.movie.media_server_files"},
}

// scanMonitoring is what a scan does with a movie it finds; the movie resolver tells only "none" from the rest.
var scanMonitoring = media.ScanMonitor{Setting: media.ScanMonitorParts, Text: "scanMonitor.movie", Options: []string{"existing", "none"}}

// RecogniseRelease implements media.RecognisingReleases.
func (Module) RecogniseRelease(title string) []media.ReleaseClaim {
	release := releasename.Read(title, parsetv.ParseReleaseGroup(title))
	if info, ok := parsemovie.Parse(title); ok {
		release = info.Release()
	}
	return works.RecogniseVideoRelease(title, release)
}

// PlacementKey implements media.AffinityKeyer.
func (Module) PlacementKey(subject media.PlacementSubject) string {
	return PlacementKey(subject.Title, subject.Year)
}

// DuplicatePolicy implements media.Deduplicating: a remake shares title and cast names rarely, never the year within reach.
func (Module) DuplicatePolicy() samework.Policy {
	return samework.Policy{CastTellsApart: true, SharedCast: true, CastContained: true, CastSupports: true, OrgSupports: true, RuntimeSupports: true}
}

func (Module) Descriptor() media.Descriptor {
	return media.Descriptor{
		FollowSubjects: []string{"person", "organisation"}, FollowsEverything: true, FollowFamily: "screen",
		RefusedPayload:  media.ProgramExtensions,
		VideoFiles:      true,
		NamesAnime:      true,
		Key:             media.Key(MediaType),
		TargetFamily:    "video",
		MetadataSources: settings.DefaultMovieSources,
		Providers:       []string{settings.SourceWikidata, settings.TVSourceTMDB, settings.TVSourceTVDB, settings.MovieSourceRadarr, settings.MovieSourceMDBList, settings.MovieSourceIMDb, settings.MovieSourceOMDb, settings.MovieSourceFanart, settings.LocalSource("jellyfin"), settings.LocalSource("emby")},
		Label:           "Movies",
		NothingToPlace:  "this film is already in the library, or the folder holds no file of it",
		GenreTree:       screen.GenreTree,
		Vocabulary: media.Vocabulary{
			Work:         media.Term{One: "Movie", Many: "Movies"},
			LeadPeople:   media.Term{One: "Director", Many: "Directors"},
			Organisation: media.Term{One: "Studio", Many: "Studios"},
		},
		Levels: Navigation{}.Levels(),
		Roles: []media.Role{
			{Key: RoleActor, Label: "Cast", Followable: true, Character: true},
			{Key: RoleDirector, Label: "Director", Lead: true, Followable: true},
			{Key: RoleWriter, Label: "Writer", Followable: true},
			{Key: RoleProducer, Label: "Producer", Followable: true},
			{Key: RoleComposer, Label: "Composer", Followable: true},
			{Key: RoleCinematographer, Label: "Cinematographer", Followable: true},
		},
		Facets:         facets,
		MonitorOptions: monitorChoices,
		WorkImage:      media.ImagePoster,
		AddKinds:       []media.Choice{{Key: "movie", Label: "Movies"}},
		AddIDs:         map[string][]media.AddID{"movie": {{Source: "tmdb", Key: ProviderTMDB}, {Source: "imdb", Key: ProviderIMDb}}},
		Kinds:          libraryKinds,
		// A held import folder is committed by hand, and a removed movie's files are left out by the scan.
		CommitsHeldImports:    true,
		ScanHonoursExclusions: true,
		UnidentifiedRetry:     media.IdentifyRetryKey,
		// Radarr leaves subtitles where they are unless asked; here they come along, as in TV.
		ExtraFiles:   media.ExtraFilesDefault{Import: true, Extensions: []string{"srt"}},
		GuessFloor:   GuessFloor,
		FileSettings: fileSettings,
		ScanMonitor:  scanMonitoring,
	}
}

// GuessFloor is the least confidence a held folder's guessed movie is placed at by "Commit anyway".
const GuessFloor = 0.75

// MissingFranchiseMembers implements media.Franchising.
func (m Module) MissingFranchiseMembers(ctx context.Context, categoryID, franchiseID int64) ([]media.FranchiseMember, error) {
	if m.Franchise == nil {
		return nil, media.ErrNotWired
	}
	return m.Franchise.MissingFranchiseMembers(ctx, categoryID, franchiseID)
}

// FranchiseFacts implements media.Franchising.
func (m Module) FranchiseFacts(ctx context.Context, franchises []media.FranchiseRef) map[int64]media.FranchiseFact {
	if m.Franchise == nil {
		return nil
	}
	return m.Franchise.FranchiseFacts(ctx, franchises)
}

// MonitorFranchise implements media.Franchising.
func (m Module) MonitorFranchise(ctx context.Context, categoryID, franchiseID int64, monitored bool) (int, error) {
	if m.Franchise == nil {
		return 0, media.ErrNotWired
	}
	return m.Franchise.MonitorFranchise(ctx, categoryID, franchiseID, monitored)
}

// PlaceFile implements media.PlacingFiles.
func (m Module) PlaceFile(ctx context.Context, categoryID, mediaObjectID int64, placement media.Placement, wholeFolder bool) (int64, int64, error) {
	if m.Files == nil {
		return 0, 0, media.ErrNotWired
	}
	return m.Files.PlaceFile(ctx, categoryID, mediaObjectID, placement, wholeFolder)
}

var (
	_ media.AffinityKeyer = Module{}
	_ media.Identifying   = Module{}
)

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
