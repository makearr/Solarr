package music

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parse"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/naming"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// MediaType is music's key: category.media_type and work.media_type carry it.
const MediaType media.Key = "music"

// Module is music as the media registry sees it. The zero value declares the type; Sweep makes it scannable.
type Module struct {
	// Feeds are the recommendation feeds (Discover); nil leaves music without them.
	Feeds media.Recommending
	// Registrations are the job types music brings, with their handlers.
	Registrations []media.JobRegistration
	// Wiring is the add, pictures, refresh and hunt services.
	media.Wiring
	Sweep scan.Sweep
	// Identifying is the import's IDENTIFY of a unit: tags, tracklist and audio.
	media.Identifying
	// Files places a library file nothing identified; nil leaves such files to wait.
	Files media.PlacingFiles
	// Realign places an album's claimed files on its tracks; nil leaves merged files where they were.
	Realign func(ctx context.Context, workID int64) error
	// Rename is what renaming a music library needs; nil leaves music without a rename.
	Rename *RenameConfig
	// Feed is music's part of the RSS sync.
	Feed
	// CutoffJob is music's part of the cutoff check.
	CutoffJob
	// Following is music's part of a follow.
	Following
	// Details reads what an album held without year and form is.
	Details Details
	// Passes are the type's periodic metadata passes.
	media.Passes
	// Searching is music's part of a search a person asks for.
	Searching
	// AcoustIDConfigured says an AcoustID key is stored; nil skips the health check.
	AcoustIDConfigured func() bool
	// AcoustIDUserKeyMissing says an application key is stored without the user key lookups need from 2027; nil skips it.
	AcoustIDUserKeyMissing func() bool
}

// HealthChecks implements media.Healthy: without AcoustID's keys, files carrying no tags cannot be recognised.
func (m Module) HealthChecks(libraries int) []media.HealthCheck {
	if libraries == 0 || m.AcoustIDConfigured == nil {
		return nil
	}
	if m.AcoustIDConfigured() {
		if m.AcoustIDUserKeyMissing == nil || !m.AcoustIDUserKeyMissing() {
			return nil
		}
		return []media.HealthCheck{{
			ID: "music_no_acoustid_user_key", Severity: media.HealthWarning,
			Message: "AcoustID refuses lookups without your own user key from 1 January 2027: add it under Metadata.",
			Link:    "/settings/metadata",
		}}
	}
	return []media.HealthCheck{{
		ID: "music_no_acoustid_key", Severity: media.HealthWarning,
		Message: "Files without tags cannot be recognised: add your free AcoustID key under Metadata.",
		Link:    "/settings/metadata",
	}}
}

// PlaceFile implements media.PlacingFiles.
func (m Module) PlaceFile(ctx context.Context, categoryID, mediaObjectID int64, placement media.Placement, wholeFolder bool) (int64, int64, error) {
	if m.Files == nil {
		return 0, 0, media.ErrNotWired
	}
	return m.Files.PlaceFile(ctx, categoryID, mediaObjectID, placement, wholeFolder)
}

// AfterMerge implements media.Merging: the files an album took over are placed on its own tracklist.
func (m Module) AfterMerge(ctx context.Context, keepID int64) error {
	if m.Realign == nil {
		return nil
	}
	return m.Realign(ctx, keepID)
}

// Rematch implements media.Rematching.
func (m Module) Rematch(ctx context.Context, categoryID, workID int64, placement media.Placement) (int64, error) {
	rematching, ok := m.Files.(media.Rematching)
	if !ok {
		return 0, media.ErrNotWired
	}
	return rematching.Rematch(ctx, categoryID, workID, placement)
}

// NameFiles implements media.Renaming.
func (m Module) NameFiles(ctx context.Context, category settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	if m.Rename == nil {
		return nil, errors.New("music: rename is not wired")
	}
	return m.Rename.NameFiles(ctx, category, workID, files)
}

// RegisterJobs implements media.Jobs.
func (m Module) RegisterJobs(register media.JobRegistrar) error {
	return media.RegisterAll(register, m.Registrations)
}

// ScanSweep implements media.Scanning.
func (m Module) ScanSweep() scan.Sweep { return m.Sweep }

// fileSettings are Lidarr's Media Management settings as a music library has them.
var fileSettings = []media.FileSetting{
	{Key: media.FileCreateEmptyLeadFolders, Text: "fileSetting.music.create_empty_artist_folders"},
	{Key: media.FileDeleteEmptyFolders, Text: "fileSetting.music.delete_empty_folders", NewLibraryDefault: "on"},
	{Key: media.FileUnmonitorDeleted, Text: "fileSetting.music.unmonitor_deleted"},
	{Key: media.FileMergeLeadAliases, Text: "fileSetting.music.merge_artist_aliases"},
	{Key: media.FileRescanAfterRefresh, Text: "fileSetting.music.rescan_after_refresh"},
	{Key: media.FileChangeFileDate, Text: "fileSetting.music.change_file_date", Options: []string{"none", "release_date"}, NewLibraryDefault: "release_date"},
	{Key: media.FileImportExtraFiles, Text: "fileSetting.music.import_extra_files"},
	{Key: media.FileExtraFileExtensions, Text: "fileSetting.music.extra_file_extensions"},
	{Key: media.FileLyrics, Text: "fileSetting.music.lyrics", Options: []string{LyricsOff, LyricsOn}},
}

// scanMonitoring is what a scan does with an album it finds that nothing wanted yet.
var scanMonitoring = media.ScanMonitor{Setting: media.ScanMonitorDiscovered, Text: "scanMonitor.music", Options: []string{"monitored", "unmonitored", "none"}}

// RecogniseRelease implements media.RecognisingReleases: the format and bitrate a name states, MP3 for a bare bitrate as the search does.
func (Module) RecogniseRelease(title string) []media.ReleaseClaim {
	attributes := parse.Parse(title).Attributes
	var out []media.ReleaseClaim
	add := func(key, value string) {
		if value != "" {
			out = append(out, media.ReleaseClaim{Key: key, Value: value})
		}
	}
	format := attributes.Format
	if format == "" && !attributes.Lossless && (attributes.BitrateKbps > 0 || attributes.VBRPreset != "") {
		format = "mp3"
	}
	add("format", format)
	if attributes.Lossless {
		add("lossless", "yes")
	}
	if attributes.BitrateKbps > 0 {
		add("bitrate", strconv.Itoa(attributes.BitrateKbps)+" kbps")
	}
	add("vbr_preset", attributes.VBRPreset)
	if attributes.BitDepth > 0 {
		add("bit_depth", strconv.Itoa(attributes.BitDepth)+"-bit")
	}
	if attributes.SampleRate > 0 {
		add("sample_rate", strconv.FormatFloat(float64(attributes.SampleRate)/1000, 'f', -1, 64)+" kHz")
	}
	add("source", attributes.Source)
	return append(out, works.RecogniseReleased(releasename.ReadAudio(title, attributes.ReleaseGroup))...)
}

// FiltersReleases implements media.ReleaseFiltering: the music search applies an album's release filters.
func (Module) FiltersReleases() {}

// PlacementKey implements media.AffinityKeyer: an album places under its artist.
func (Module) PlacementKey(subject media.PlacementSubject) string {
	return artistAffinityKey(subject.Lead)
}

// DuplicatePolicy implements media.Deduplicating: another credit or label is another release, and only its artist makes it the same one.
func (Module) DuplicatePolicy() samework.Policy {
	return samework.Policy{MakerIsIdentity: true, CastEqual: true, OrgsTellUnsure: true, ReleasesRepeatTitles: true}
}

// Descriptor implements media.Module.
func (Module) Descriptor() media.Descriptor {
	return media.Descriptor{
		FollowSubjects:        []string{"person", "organisation"},
		RefusedPayload:        media.ProgramExtensions,
		LossyAudio:            []string{".mp3", ".aac", ".ogg", ".opus", ".wma"},
		Key:                   MediaType,
		Label:                 "Music",
		NothingToPlace:        "every track in this folder is already in the library, or none is a track of that album",
		OptionalVideoSubtypes: VideoSubtypes(),
		VideoKinds:            []string{kindConcertVideos, kindMusicVideos},
		NoStartingLanguages:   true,
		FetchesOwnPictures:    true,
		MetadataSources:       append([]string{settings.SourceWikidata}, settings.DefaultMetadataSourceOrder...),
		Providers:             []string{settings.SourceWikidata, settings.SourceBrainzMash, settings.SourceLidarrProxy, settings.SourceMusicBrainz, settings.LocalSource("jellyfin"), settings.LocalSource("emby"), settings.LocalSource("navidrome")},
		ExtraProviders:        []string{settings.MovieSourceFanart, settings.SourceTheAudioDB, settings.SourceCoverArtArchive, settings.SourceListenBrainz, settings.SourceDeezer, settings.SourceITunesMusic, settings.SourceLastFM, settings.SourceDiscogs, settings.SourceSpotify, settings.SourceAcoustID},
		GenreTree:             GenreTree,
		Vocabulary: media.Vocabulary{
			Work:         media.Term{One: "Album", Many: "Albums"},
			Part:         media.Term{One: "Track", Many: "Tracks"},
			Group:        media.Term{One: "Disc", Many: "Discs"},
			LeadPeople:   media.Term{One: "Artist", Many: "Artists"},
			Organisation: media.Term{One: "Label", Many: "Labels"},
		},
		Levels: Navigation{}.Levels(),
		Roles: []media.Role{
			{Key: "artist", Label: "Artist", Lead: true, Followable: true},
		},
		FollowOptions: followOptions,
		Facets:        facets,
		SearchTerms:   termChoices,
		WorkImage:     media.ImageCover,
		AddKinds:      []media.Choice{{Key: "album", Label: "Albums"}, {Key: "artist", Label: "Artists"}},
		AddIDs: map[string][]media.AddID{
			"album":  {{Source: "musicbrainz", Key: ProviderReleaseGroup}},
			"artist": {{Source: "musicbrainz", Key: ProviderArtist}},
		},
		Kinds:              libraryKinds,
		CommitsHeldImports: true,
		PairsHeldImports:   true,
		DuplicatesByName:   true,
		RetagsReleases:     true,
		// Lidarr's: off, and when on lyrics, cue sheets, rip logs and release notes.
		ExtraFiles:        media.ExtraFilesDefault{Extensions: []string{"lrc", "cue", "log", "nfo"}},
		FileSettings:      fileSettings,
		ScanMonitor:       scanMonitoring,
		UnidentifiedRetry: media.IdentifyRetryKey,
		SearchesLibrary:   true,
		CoverSources:      true,
	}
}

// PartPosition implements media.Numbering: "disc2:track3" is track 3 under "Disc 2", as Lidarr heads a release's discs.
func (Module) PartPosition(ref string) (section, number string) {
	var disc, track int
	if _, err := fmt.Sscanf(ref, "disc%d:track%d", &disc, &track); err != nil {
		return "", ref
	}
	return "Disc " + strconv.Itoa(disc), strconv.Itoa(track)
}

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

var _ media.AffinityKeyer = Module{}

var _ media.ReleaseFiltering = Module{}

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

// ChooseKeeper implements media.DuplicateKeeping.
func (Module) ChooseKeeper(snapshot *settings.Snapshot, categoryID int64, files []media.KeeperFile) (int, string) {
	return ChooseKeeper(snapshot, categoryID, files)
}

var _ media.Identifying = Module{}
