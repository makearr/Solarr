package adult

import (
	"context"
	"fmt"
	"regexp"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/naming"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Module is the adult media type as the media registry sees it. The zero value declares the type; Sweep makes it
// scannable.
type Module struct {
	// Identifying is the type's IDENTIFY, the one its import and its library scan ask.
	media.Identifying
	// Registrations are the job types the module brings, with their handlers.
	Registrations []media.JobRegistration
	// Wiring is the add, pictures, refresh and hunt services.
	media.Wiring
	Sweep scan.Sweep
	// Feed is the module's part of the RSS sync.
	Feed
	// CutoffJob is the module's part of the cutoff check.
	CutoffJob
	// Searching is the module's part of a search a person asks for (NewSearching).
	works.Searching
	// Files places a library file nothing identified; nil leaves such files to wait.
	Files media.PlacingFiles
	// Service applies a monitor option to a scene a library holds.
	Service Service
	// Passes are the type's periodic metadata passes.
	media.Passes
	// Rename names a scene's files for a rename; nil leaves scenes without one.
	Rename *RenameConfig
	// Follow adds a performer's or studio's scenes to a library that follows them; nil leaves them unfollowable.
	Follow *Following
	// Scenes lists a performer's scenes the library lacks; nil leaves the page without them.
	Scenes *PerformerScenes
	// Feeds are the recommendation feeds (Discover); nil leaves adult libraries without them.
	Feeds media.Recommending
}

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

// KnownFor implements media.Profiling.
func (m Module) KnownFor(ctx context.Context, personID, categoryID int64) ([]media.KnownFor, error) {
	if m.Scenes == nil {
		return nil, nil
	}
	return m.Scenes.KnownFor(ctx, personID, categoryID)
}

// OrganisationKnownFor implements media.OrganisationProfiling.
func (m Module) OrganisationKnownFor(ctx context.Context, organisationID, categoryID int64) ([]media.KnownFor, error) {
	if m.Scenes == nil {
		return nil, nil
	}
	return m.Scenes.OrganisationKnownFor(ctx, organisationID, categoryID)
}

// NameFiles implements media.Renaming.
func (m Module) NameFiles(ctx context.Context, category settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	if m.Rename == nil {
		return nil, fmt.Errorf("adult: rename is not wired")
	}
	return m.Rename.NameFiles(ctx, category, workID, files)
}

// ScanSweep implements media.Scanning.
func (m Module) ScanSweep() scan.Sweep { return m.Sweep }

// RegisterJobs implements media.Jobs.
func (m Module) RegisterJobs(register media.JobRegistrar) error {
	return media.RegisterAll(register, m.Registrations)
}

// FiltersReleases implements media.ReleaseFiltering: the judge applies a scene's release filters.
func (Module) FiltersReleases() {}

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

// ApplyMonitorOption implements media.Monitoring.
func (m Module) ApplyMonitorOption(ctx context.Context, _, workID int64, option string, _ bool) error {
	if !MonitorOption(option).Valid() {
		return fmt.Errorf("%w: %q", media.ErrUnknownMonitorOption, option)
	}
	return m.Service.ApplyMonitor(ctx, workID, MonitorOption(option))
}

// fileSettings are the Media Management settings a library of scenes has.
func fileSettings() []media.FileSetting {
	return []media.FileSetting{
		{Key: media.FileDeleteEmptyFolders, Text: "fileSetting.adult.delete_empty_folders", NewLibraryDefault: "on"},
		{Key: media.FileUnmonitorDeleted, Text: "fileSetting.adult.unmonitor_deleted"},
		{Key: media.FileImportExtraFiles, Text: "fileSetting.adult.import_extra_files"},
		{Key: media.FileExtraFileExtensions, Text: "fileSetting.adult.extra_file_extensions"},
		{Key: media.FileMediaServerFiles, Text: "fileSetting.adult.media_server_files"},
		{Key: media.FileChangeFileDate, Text: "fileSetting.adult.change_file_date", Options: []string{"none", "release_date"}},
	}
}

// leadingStudio is the "[Studio]" a scene release starts with, which is no anime group.
var leadingStudio = regexp.MustCompile(`^\s*\[[^\]]*\]\s*`)

// RecogniseRelease implements media.RecognisingReleases.
func (Module) RecogniseRelease(title string) []media.ReleaseClaim {
	return works.RecogniseVideoRelease(title, releasename.Read(title, parsetv.ParseReleaseGroup(leadingStudio.ReplaceAllString(title, ""))))
}

// PlacementKey implements media.AffinityKeyer.
func (Module) PlacementKey(subject media.PlacementSubject) string { return PlacementKey(subject.Title) }

// DuplicatePolicy implements media.Deduplicating: scene titles repeat, so casts must hold each other and the release dates lie within a week.
func (Module) DuplicatePolicy() samework.Policy {
	return samework.Policy{CastTellsApart: true, SharedCast: true, CastContained: true, CastSupports: true, OrgWithRuntime: true, DaysApart: 7, CastAsTitleUnsure: true}
}

func (Module) Descriptor() media.Descriptor {
	return media.Descriptor{
		FollowSubjects: []string{"person", "organisation"}, FollowFamily: "adult",
		RefusedPayload:      media.ProgramExtensions,
		TargetFamily:        "video",
		MetadataSources:     settings.DefaultAdultSources,
		Providers:           []string{settings.SourceWikidata, settings.AdultSourceWhisparr, settings.AdultSourceStashDB, settings.AdultSourceThePornDB, settings.AdultSourceFansDB, settings.LocalSource("stash")},
		NoStartingLanguages: true,
		VideoFiles:          true,
		AdoptsVideoWorks:    true,
		StashPhash:          true,
		Key:                 MediaType,
		Adult:               true,
		Label:               "Adult",
		NothingToPlace:      "this scene is already in the library, or the folder holds no file of it",
		GenreTree:           GenreTree,
		Vocabulary: media.Vocabulary{
			Work:         media.Term{One: "Scene", Many: "Scenes"},
			LeadPeople:   media.Term{One: "Performer", Many: "Performers"},
			Organisation: media.Term{One: "Studio", Many: "Studios"},
		},
		Levels: Levels(),
		Roles: []media.Role{
			{Key: RolePerformer, Label: "Performer", Lead: true, Followable: true},
			{Key: RoleDirector, Label: "Director", Followable: true},
		},
		Facets: facets(),
		MonitorOptions: []media.Choice{
			{Key: string(MonitorScene), Label: "Scene only"},
			{Key: string(MonitorNone), Label: "None"},
		},
		WorkImage: media.ImagePoster,
		AddKinds:  []media.Choice{{Key: MediaType, Label: "Scenes"}, {Key: KindPerformer, Label: "Performers"}},
		AddIDs: map[string][]media.AddID{
			MediaType: {{Source: ProviderStashDB, Key: ProviderStashDB}, {Source: ProviderThePornDB, Key: ProviderThePornDB}, {Source: ProviderFansDB, Key: ProviderFansDB}},
			KindPerformer: {
				{Source: ProviderStashDB, Key: ProviderStashDB + performerSuffix}, {Source: ProviderThePornDB, Key: ProviderThePornDB + performerSuffix},
				{Source: ProviderFansDB, Key: ProviderFansDB + performerSuffix},
			},
		},
		Kinds: kinds(),
		// A held import file is committed by hand, and a removed scene's file is left out by the scan.
		CommitsHeldImports:    true,
		ScanHonoursExclusions: true,
		UnidentifiedRetry:     media.IdentifyRetryKey,
		ExtraFiles:            media.ExtraFilesDefault{Import: true, Extensions: []string{"srt", "nfo", "jpg"}},
		GuessFloor:            GuessFloor,
		FileSettings:          fileSettings(),
		ScanMonitor:           media.ScanMonitor{Setting: media.ScanMonitorParts, Text: "scanMonitor.adult", Options: []string{"existing", "none"}},
	}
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

// ImportListTypes implements media.ListResolving: the scenes of a stash-box account's favourites.
func (Module) ImportListTypes() []media.ListType { return []media.ListType{media.ListStashFavourites} }

// ResolveListEntry implements media.ListResolving: an entry is a scene its server names, added by that server's id.
func (Module) ResolveListEntry(_ context.Context, entry media.ListEntry) (media.ListMatch, error) {
	for _, id := range entry.IDs {
		if _, named := NamedIDs(id.Provider, id.ExternalID); named {
			return media.ListMatch{ProviderID: id, Found: true}, nil
		}
	}
	return media.ListMatch{}, nil
}

var _ media.PlacingFiles = Module{}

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
