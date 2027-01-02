package tv

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/screen"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/naming"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Module is TV as the media registry sees it. The zero value declares the type; Sweep makes it scannable.
type Module struct {
	// Identifying is the type's IDENTIFY, the one its import and its library scan ask.
	media.Identifying
	// Feeds reads the library type's recommendation charts; nil recommends nothing.
	Feeds media.Recommending
	// TMDBConfigured says the owner has stored a TMDB key; nil leaves the missing-key check out.
	TMDBConfigured func() bool
	// SourcesPaused names the TV providers whose circuit is open right now; nil leaves the source checks out.
	SourcesPaused func() []string
	// SceneNumberingDown says TheXEM is not answering; nil leaves the check out.
	SceneNumberingDown func() bool
	// Registrations are job types TV brings besides the ones named below, with their handlers.
	Registrations []media.JobRegistration
	// Wiring is the add, pictures, refresh and hunt services.
	media.Wiring
	Sweep scan.Sweep
	// Files places a library file nothing identified; nil leaves such files to wait.
	Files media.PlacingFiles
	// Feed is TV's part of the RSS sync.
	Feed
	// CutoffJob is TV's part of the cutoff check.
	CutoffJob
	// ServerFiles writes Jellyfin and Kodi files; nil leaves the job unregistered.
	ServerFiles *ServerFilesJob
	// SharedFiles places episodes two series share; nil leaves the job unregistered.
	SharedFiles *SharedFilesJob
	// Renumber numbers a series by another of TheTVDB's orderings; nil offers none.
	Renumber media.Renumbering
	// Following is TV's part of a follow.
	Following
	// Profiling is TV's part of a person's page.
	Profiling
	// Passes are the type's periodic metadata passes.
	media.Passes
	// Searching is TV's part of a search a person asks for.
	Searching
	// Lists is TV's part of an import list.
	Lists Lists
	// Franchise is TV's part of a series' collections; nil leaves them to hand.
	Franchise media.Franchising
	// FranchisePass finds the franchises series belong to; nil leaves the job unregistered.
	FranchisePass *FranchisePass
	// Crossovers finds the episodes that are one broadcast under two series; nil leaves the job unregistered.
	Crossovers *CrossoverJob
	// Rename names a series' files for a rename; nil leaves TV without one.
	Rename *RenameConfig
}

// RatingAge implements media.Rating.
func (Module) RatingAge(rating string) (int64, bool) { return screen.RatingAge(rating) }

// NameFiles implements media.Renaming.
func (m Module) NameFiles(ctx context.Context, category settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	if m.Rename == nil {
		return nil, fmt.Errorf("tv: rename is not wired")
	}
	return m.Rename.NameFiles(ctx, category, workID, files)
}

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

// ScanSweep implements media.Scanning.
func (m Module) ScanSweep() scan.Sweep { return m.Sweep }

// HealthChecks implements media.Healthy: TMDB, the one TV provider that needs the owner's own key, is not set up.
func (m Module) HealthChecks(libraries int) []media.HealthCheck {
	if libraries == 0 {
		return nil
	}
	var checks []media.HealthCheck
	if m.TMDBConfigured != nil && !m.TMDBConfigured() {
		checks = append(checks, media.HealthCheck{
			ID: "tv_no_tmdb_key", Severity: media.HealthWarning,
			Message: "TV works without a TMDB key, but cast, crew, guest stars, networks and artwork come from TMDB: add your free key under Metadata.",
			Link:    "/settings/metadata",
		})
	}
	if m.SourcesPaused != nil {
		for _, source := range m.SourcesPaused() {
			checks = append(checks, media.HealthCheck{
				ID: "tv_source_down_" + strings.ToLower(source), Severity: media.HealthWarning,
				Message: source + " is not answering, so TV lookups fall through to the next source in the library's order until it recovers.",
				Link:    "/settings/metadata",
			})
		}
	}
	if m.SceneNumberingDown != nil && m.SceneNumberingDown() {
		checks = append(checks, media.HealthCheck{
			ID: "tv_xem_down", Severity: media.HealthWarning,
			Message: "TheXEM is not answering: series keep the scene numbers last fetched, and series added meanwhile are searched by TheTVDB's numbers only.",
			Link:    "/settings/metadata",
		})
	}
	return checks
}

// FiltersReleases implements media.ReleaseFiltering: the TV judge applies a series' release filters.
func (Module) FiltersReleases() {}

// GapCounting implements media.GapCounting: episodes are owed one by one, season 0 (specials) never is.
func (Module) GapCounting() (mediaType, specialsPattern string) { return MediaType, "s00:%" }

// PlacedByPart implements media.PlacedByPart: a file attached to an episode is identified.
func (Module) PlacedByPart() string { return MediaType }

// ImportListTypes implements media.ListResolving.
func (m Module) ImportListTypes() []media.ListType { return m.Lists.ImportListTypes() }

// ResolveListEntry implements media.ListResolving.
func (m Module) ResolveListEntry(ctx context.Context, entry media.ListEntry) (media.ListMatch, error) {
	return m.Lists.ResolveListEntry(ctx, entry)
}

// PlaceFile implements media.PlacingFiles.
func (m Module) PlaceFile(ctx context.Context, categoryID, mediaObjectID int64, placement media.Placement, wholeFolder bool) (int64, int64, error) {
	if m.Files == nil {
		return 0, 0, media.ErrNotWired
	}
	return m.Files.PlaceFile(ctx, categoryID, mediaObjectID, placement, wholeFolder)
}

// NamingAfter implements media.Renumbering.
func (m Module) NamingAfter(ctx context.Context, workID int64, basis string) (media.Renaming, error) {
	if m.Renumber == nil {
		return nil, media.ErrNotWired
	}
	return m.Renumber.NamingAfter(ctx, workID, basis)
}

// NumberingChoices implements media.Renumbering.
func (m Module) NumberingChoices(ctx context.Context, workID int64) ([]media.Choice, string, error) {
	if m.Renumber == nil {
		return nil, "", media.ErrNotWired
	}
	return m.Renumber.NumberingChoices(ctx, workID)
}

// PlanNumbering implements media.Renumbering.
func (m Module) PlanNumbering(ctx context.Context, workID int64, basis string) (media.NumberingPlan, error) {
	if m.Renumber == nil {
		return media.NumberingPlan{}, media.ErrNotWired
	}
	return m.Renumber.PlanNumbering(ctx, workID, basis)
}

// ApplyNumbering implements media.Renumbering.
func (m Module) ApplyNumbering(ctx context.Context, workID int64, basis string) (media.NumberingPlan, error) {
	if m.Renumber == nil {
		return media.NumberingPlan{}, media.ErrNotWired
	}
	return m.Renumber.ApplyNumbering(ctx, workID, basis)
}

// ReleaseLabel implements media.Labelling.
func (Module) ReleaseLabel(releaseTitle, itemRef string, now time.Time) string {
	return ReleaseLabel(releaseTitle, itemRef, now)
}

// RegisterJobs implements media.Jobs.
func (m Module) RegisterJobs(register media.JobRegistrar) error {
	if err := media.RegisterAll(register, m.Registrations); err != nil {
		return err
	}
	if m.SharedFiles != nil {
		if err := register(SharedFilesDefinition, m.SharedFiles); err != nil {
			return err
		}
	}
	if m.Crossovers != nil {
		if err := register(CrossoverDefinition, m.Crossovers); err != nil {
			return err
		}
	}
	if m.FranchisePass != nil {
		if err := register(FranchisePassDefinition, m.FranchisePass); err != nil {
			return err
		}
	}
	if m.ServerFiles != nil {
		return register(ServerFilesDefinition, m.ServerFiles)
	}
	return nil
}

// fileSettings are Sonarr's Media Management settings as a TV library has them, and the media server and crossover ones.
var fileSettings = []media.FileSetting{
	{Key: media.FileDeleteEmptyFolders, Text: "fileSetting.tv.delete_empty_folders", NewLibraryDefault: "on"},
	{Key: media.FileUnmonitorDeleted, Text: "fileSetting.tv.unmonitor_deleted"},
	{Key: media.FileEpisodeTitleRequired, Text: "fileSetting.tv.episode_title_required", Options: []string{"always", "bulk_season", "never"}},
	{Key: media.FileChangeFileDate, Text: "fileSetting.tv.change_file_date", Options: []string{"none", "release_date"}, NewLibraryDefault: "release_date"},
	{Key: media.FileImportExtraFiles, Text: "fileSetting.tv.import_extra_files"},
	{Key: media.FileExtraFileExtensions, Text: "fileSetting.tv.extra_file_extensions"},
	{Key: media.FileMediaServerFiles, Text: "fileSetting.tv.media_server_files"},
	{Key: media.FileMonitorNewGroups, Text: "fileSetting.tv.monitor_new_seasons"},
	{Key: media.FileSharedFileFallback, Text: "fileSetting.tv.shared_file_fallback", Options: []string{"copy", "symlink"}},
}

// scanMonitoring is what a scan monitors of a series it finds; Sonarr adopts a library as "all", which would hunt every gap.
var scanMonitoring = media.ScanMonitor{Setting: media.ScanMonitorParts, Text: "scanMonitor.tv", Options: []string{"existing", "all", "none"}}

// RecogniseRelease implements media.RecognisingReleases.
func (Module) RecogniseRelease(title string) []media.ReleaseClaim {
	release := releasename.Read(title, parsetv.ParseReleaseGroup(title))
	// No clock is needed: only the numbering is read, and no air date.
	if info, ok := parsetv.Parse(title, time.Time{}); ok {
		release = info.Release()
	}
	return works.RecogniseVideoRelease(title, release)
}

// PlacementKey implements media.AffinityKeyer.
func (Module) PlacementKey(subject media.PlacementSubject) string { return PlacementKey(subject.Title) }

// DuplicatePolicy implements media.Deduplicating: a series is the same one by its year and its cast or network.
func (Module) DuplicatePolicy() samework.Policy {
	return samework.Policy{CastTellsApart: true, SharedCast: true, CastContained: true, CastSupports: true, OrgSupports: true, RuntimeSupports: true}
}

func (Module) Descriptor() media.Descriptor {
	return media.Descriptor{
		RefusedPayload:  media.ProgramExtensions,
		Key:             media.Key(MediaType),
		NamesAnime:      true,
		TargetFamily:    "video",
		MetadataSources: settings.DefaultSeriesSources,
		Providers:       []string{settings.SourceWikidata, settings.TVSourceSkyhook, settings.TVSourceTMDB, settings.TVSourceTVDB, settings.TVSourceTVmaze, settings.TVSourceAniList, settings.TVSourceKitsu, settings.TVSourceMAL, settings.TVSourceAniDB, settings.MovieSourceIMDb, settings.MovieSourceOMDb, settings.MovieSourceFanart, settings.LocalSource("jellyfin"), settings.LocalSource("emby")},
		ExtraProviders:  []string{settings.SourceAnimeIDs, settings.SourceTheXEM},
		Label:           "TV",
		NothingToPlace:  "every episode in this folder is already in the library, or none is an episode of that series",
		GenreTree:       screen.GenreTree,
		Vocabulary: media.Vocabulary{
			Work:         media.Term{One: "Series", Many: "Series"},
			Part:         media.Term{One: "Episode", Many: "Episodes"},
			Group:        media.Term{One: "Season", Many: "Seasons"},
			LeadPeople:   media.Term{One: "Cast member", Many: "Cast"},
			Organisation: media.Term{One: "Network", Many: "Networks"},
		},
		Levels: Navigation{}.Levels(),
		Roles: []media.Role{
			{Key: "actor", Label: "Cast", Followable: true, Character: true},
			{Key: "creator", Label: "Creator", Followable: true},
			{Key: "showrunner", Label: "Showrunner", Followable: true},
			{Key: "executive_producer", Label: "Executive producer", Followable: true},
			{Key: "producer", Label: "Producer", Followable: true},
			{Key: "composer", Label: "Composer", Followable: true},
			{Key: "director", Label: "Director", Followable: true, PartScoped: true},
			{Key: "writer", Label: "Writer", Followable: true, PartScoped: true},
			{Key: "guest_star", Label: "Guest star", PartScoped: true, Character: true},
		},
		FollowOptions:  followOptions,
		FollowSubjects: []string{"person", "organisation"}, FollowsEverything: true, FollowFamily: "screen",
		Facets:         facets,
		MonitorOptions: monitorChoices,
		WorkImage:      media.ImagePoster,
		WantedGrain:    media.WantedParts,
		VideoFiles:     true,
		AddKinds:       []media.Choice{{Key: "series", Label: "Series"}},
		AddIDs:         map[string][]media.AddID{"series": {{Source: "tvdb", Key: ProviderTVDB}, {Source: "tmdb", Key: ProviderTMDB}}},
		// The consumer refuses to add an excluded series (Service.excluded).
		CommitsHeldImports:    true,
		ScanHonoursExclusions: true,
		// Sonarr brings subtitles along; a hand-named folder guessed below this is named by a person instead.
		ExtraFiles:        media.ExtraFilesDefault{Import: true, Extensions: []string{"srt"}},
		GuessFloor:        GuessFloor,
		Kinds:             libraryKinds,
		FileSettings:      fileSettings,
		ScanMonitor:       scanMonitoring,
		UnidentifiedRetry: media.IdentifyRetryKey,
	}
}

// GuessFloor is the least confidence a held folder's guessed series is placed at by "Commit anyway": a folder named by
// hand guesses wrongly at 60% (seen: "my recordings" took a series with "Recordings" in its name).
const GuessFloor = 0.75

// NamingScheme implements media.Naming.
func (Module) NamingScheme() naming.Scheme { return NamingScheme }

// DefaultNamingProfile implements media.Naming.
func (Module) DefaultNamingProfile() settings.NamingProfile { return DefaultNamingProfile() }

// ValidateNaming implements media.Naming.
func (Module) ValidateNaming(profile settings.NamingProfile) error { return ValidateNaming(profile) }

// NamingExamples implements media.Naming.
func (Module) NamingExamples(profile settings.NamingProfile) []media.NamingExample {
	var out []media.NamingExample
	for _, example := range NamingExamples(NamingFor(&profile)) {
		out = append(out, media.NamingExample{Label: example.Label, Path: example.Path})
	}
	return out
}

// PartPosition implements media.Numbering: "s03:e07" is episode 7, its season being the group.
func (Module) PartPosition(ref string) (section, number string) {
	_, episode, ok := ParseMediaRef(ref)
	if !ok {
		return "", ref
	}
	return "", strconv.Itoa(episode)
}

// GroupLabel implements media.Grouping: "s03" is "Season 3", "s00" the specials.
func (Module) GroupLabel(ref string) string {
	season, err := strconv.Atoi(strings.TrimPrefix(ref, "s"))
	switch {
	case err != nil || !strings.HasPrefix(ref, "s"):
		return ref
	case season == 0:
		return "Specials"
	default:
		return "Season " + strconv.Itoa(season)
	}
}

// monitorChoices are Sonarr's monitor options, as a series' Monitor menu offers them.
var monitorChoices = []media.Choice{
	{Key: string(MonitorAll), Label: "All episodes"}, {Key: string(MonitorFuture), Label: "Future episodes"},
	{Key: string(MonitorMissing), Label: "Missing episodes"}, {Key: string(MonitorExisting), Label: "Existing episodes"},
	{Key: string(MonitorRecent), Label: "Recent episodes"}, {Key: string(MonitorPilot), Label: "Pilot episode"},
	{Key: string(MonitorFirstSeason), Label: "First season"}, {Key: string(MonitorLastSeason), Label: "Last season"},
	{Key: string(MonitorNone), Label: "None"},
}

// ApplyMonitorOption implements media.Monitoring.
func (m Module) ApplyMonitorOption(ctx context.Context, categoryID, workID int64, option string, withSpecials bool) error {
	if !MonitorOption(option).Valid() {
		return fmt.Errorf("%w: %q", media.ErrUnknownMonitorOption, option)
	}
	return m.Service.ApplyMonitor(ctx, categoryID, workID, MonitorOption(option), withSpecials)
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

var _ media.Seasonal = Module{}

// SeasonOpeners implements media.Seasonal.
func (Module) SeasonOpeners() string { return "s%:e01" }

// OpenedSeason implements media.Seasonal.
func (Module) OpenedSeason(ref string) int {
	season, episode, ok := ParseMediaRef(ref)
	if !ok || episode != 1 {
		return 0
	}
	return season
}

// Recommend implements media.Recommending.
func (m Module) Recommend(ctx context.Context, query media.RecommendQuery) ([]media.Recommendation, bool, error) {
	if m.Feeds == nil {
		return nil, false, media.ErrNotWired
	}
	return m.Feeds.Recommend(ctx, query)
}
