package music

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// DefaultAcceptThreshold stops the chain once a candidate is that likely right; DefaultAmbiguityThreshold is the one identification threshold (import.auto_commit_confidence's default) for scan and import.
const (
	DefaultAcceptThreshold    = 0.9
	DefaultAmbiguityThreshold = 0.9
)

// Categories answers what a scan does with an album nobody asked for (section 19.6); asked fresh per batch, never cached.
type Categories interface {
	Category(id int64) (settings.Category, bool)
	ProfileFor(category settings.Category, fallback int64) int64
}

// CategoryFinder resolves the category for discovery when nothing is configured (a subscription has no root to inherit from), including a by-id lookup preferred when recorded.
type CategoryFinder interface {
	Categories
	CategoryForMediaType(mediaType string) (settings.Category, bool)
}

// Consumer records what a scan found (plan/09 section 11): the shared consumer registers, identifies with music's
// Matcher and records the works, the Review queue and attempts; music adds each album's wanted item with its tracks
// aligned (section 19.6) and an unverified album's artist, and records a music library's video files itself.
type Consumer struct {
	shared       works.Consumer
	fsys         fsx.FS
	physical     library.Physical
	identity     library.Identity
	unidentified library.Unidentified
	matcher      Matcher
	videos       VideoLookup
	clock        clock.Clock
	logger       *slog.Logger

	// desired, categories and defaultProfileID are optional together: unset means identification without discovery, never a panic.
	desired          *library.Desired
	people           *library.People
	categories       Categories
	defaultProfileID int64
	videoProfile     func() int64
}

// ConsumerConfig is required except Attempts, Videos, Logger and the Desired/Categories/DefaultProfileID trio, which are omitted together to disable discovery.
type ConsumerConfig struct {
	FS           fsx.FS
	Physical     library.Physical
	Identity     library.Identity
	Unidentified library.Unidentified
	// Attempts records each file's identification run beyond its embedded MBIDs; nil records none.
	Attempts *library.Attempts
	// Matcher identifies the scanned files in place, the import's Matcher; its zero value reads embedded MBIDs only.
	Matcher Matcher
	// Videos names the video files of a music library from MusicBrainz. Nil leaves them unverified.
	Videos VideoLookup
	Clock  clock.Clock
	Logger *slog.Logger
	// Desired, Categories and DefaultProfileID together turn on section 19.6's
	// scan-time discovery. DefaultProfileID is used when a category has no
	// quality profile of its own configured yet (todo 4.3's own gap).
	Desired    *library.Desired
	Categories Categories
	// People credits an unverified album's artist (D6); optional.
	People           *library.People
	DefaultProfileID int64
	// VideoProfile is the quality profile of the library's videos, zero for none; nil gives them the library's own.
	VideoProfile func() int64
	// OtherTypes reads a folder as other media types would, listed beside the files a scan holds; nil lists none.
	OtherTypes batch.Readings
}

// NewConsumer builds it.
func NewConsumer(config ConsumerConfig) Consumer {
	matcher := config.Matcher
	if matcher.logger == nil {
		matcher = NewMatcher(MatcherConfig{Logger: config.Logger})
	}
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	matcher.videos, matcher.videoReads = config.Videos, works.NewPendingAdds[videoRead]()
	matcher.kindOf = func(categoryID int64) string {
		if config.Categories == nil {
			return ""
		}
		category, _ := config.Categories.Category(categoryID)
		return category.Kind
	}
	videoProfile := config.VideoProfile
	if videoProfile == nil {
		videoProfile = func() int64 { return 0 }
	}
	c := Consumer{
		fsys: config.FS, physical: config.Physical, identity: config.Identity,
		unidentified: config.Unidentified, matcher: matcher, videos: config.Videos,
		clock: config.Clock, logger: logger,
		desired: config.Desired, categories: config.Categories, defaultProfileID: config.DefaultProfileID, videoProfile: videoProfile,
		people: config.People,
	}
	identity := config.Identity
	shared := works.ConsumerConfig{
		MediaType: "music", Plural: "albums", UnitOf: matcher.UnitOf, Matcher: matcher,
		FS: config.FS, Physical: config.Physical, Unidentified: config.Unidentified, Clock: config.Clock, Logger: logger,
		Identity: &identity, Attempts: config.Attempts, Desired: config.Desired, Categories: config.Categories, Profiles: config.Categories,
		// ADR-39's claimed half, read from the release folder's name.
		Claim: func(folder string) (library.AttributeClaim, bool) {
			return attributeClaimFromReleaseName(path.Base(folder)), true
		},
		Unclaimed: func(observed scan.Observed) bool { return IsVideoFile(observed.File.RelPath) },
		// Change File Date sets a track to its release date.
		FileDate: func(observed scan.Observed) (time.Time, bool) {
			return parseReleaseDate(observed.Probe.Tags.First("date", "originaldate", "year"))
		},
		// A folder at a time: a slow fingerprint lookup cut by the scan's time slice redoes one folder, not the batch.
		RecordEvery: 1,
		AfterRecord: c.afterRecord,
		OtherTypes:  config.OtherTypes,
	}
	c.shared = works.NewConsumer(shared)
	return c
}

// Observe records a music library's video files itself, then has the shared consumer record the rest.
func (c Consumer) Observe(
	ctx context.Context, root settings.RootFolder, categoryID int64, batch []scan.Observed,
) error {
	// Every lookup the scan makes follows the library's own provider order.
	ctx = musicbrainz.ForLibrary(ctx, categoryID)
	return c.shared.Observe(ctx, root, categoryID, batch)
}

// DiscoverWanted is section 19.6's discovery shared with import commit so there is one policy, not two; an unenriched tracklist is aligned later from recorded claims. A no-op without desired/categories, category 0, or monitor_discovered=none.
func DiscoverWanted(
	ctx context.Context, desired *library.Desired, categories Categories, cl clock.Clock,
	defaultProfileID, categoryID, workID int64, candidates []TrackFile,
) error {
	return discoverWanted(ctx, desired, categories, cl, defaultProfileID, categoryID, workID, candidates, "")
}

// discoverWanted is DiscoverWanted where an import says what a newly wanted album is monitored for.
func discoverWanted(
	ctx context.Context, desired *library.Desired, categories Categories, cl clock.Clock,
	defaultProfileID, categoryID, workID int64, candidates []TrackFile, monitor string,
) error {
	if desired == nil || categories == nil || categoryID == 0 {
		return nil
	}
	category, found := categories.Category(categoryID)
	if !found || category.MonitorDiscovered == settings.MonitorDiscoveredNone {
		return nil
	}
	monitored := category.MonitorDiscovered == settings.MonitorDiscoveredMonitored
	switch monitor {
	case batch.MonitorNone, batch.MonitorFuture:
		monitored = false
	case batch.MonitorAll:
		monitored = true
	}
	now := cl.Now().Unix()

	item, err := desired.EnsureAlbumItem(ctx, library.AlbumRequest{
		WorkID: workID, CategoryID: categoryID, ProfileID: libraryProfile(category, defaultProfileID), Monitored: monitored,
	})
	if err != nil {
		return fmt.Errorf("ensure album item for work %d: %w", workID, err)
	}
	if err := desired.RecordTrackClaims(ctx, trackClaims(candidates)); err != nil {
		return fmt.Errorf("track claims for work %d: %w", workID, err)
	}
	return alignAlbum(ctx, desired, item.ID, workID, candidates, now)
}

// AlignClaimedFiles aligns a work's files, from what scan or import claimed for them, to its
// tracklist: enrichment brings the tracklist after a first scan identified the album.
func AlignClaimedFiles(ctx context.Context, desired *library.Desired, cl clock.Clock, workID int64) error {
	items, err := desired.AlbumItemsForWork(ctx, workID)
	if err != nil || len(items) == 0 {
		return err
	}
	claims, err := desired.TrackClaimsForWork(ctx, workID)
	if err != nil || len(claims) == 0 {
		return err
	}
	candidates := make([]TrackFile, len(claims))
	for i, claim := range claims {
		candidates[i] = TrackFile{
			MediaObjectID: claim.MediaObjectID, Disc: int(claim.Disc), Track: int(claim.Track),
			Title: claim.Title, RecordingMBID: claim.RecordingMBID,
		}
	}
	for _, item := range items {
		if err := alignAlbum(ctx, desired, item.ID, workID, candidates, cl.Now().Unix()); err != nil {
			return err
		}
	}
	return nil
}

func trackClaims(files []TrackFile) []library.TrackClaim {
	claims := make([]library.TrackClaim, 0, len(files))
	for _, file := range files {
		if file.MediaObjectID != 0 {
			claims = append(claims, library.TrackClaim{
				MediaObjectID: file.MediaObjectID, Disc: int64(file.Disc), Track: int64(file.Track),
				Title: file.Title, RecordingMBID: file.RecordingMBID,
			})
		}
	}
	return claims
}

// alignAlbum attaches candidates to whichever of the item's parts are not covered yet.
func alignAlbum(
	ctx context.Context, desired *library.Desired, itemID, workID int64, candidates []TrackFile, now int64,
) error {
	unfilled, err := desired.UnfilledParts(ctx, itemID, workID)
	if err != nil {
		return fmt.Errorf("unfilled parts for work %d: %w", workID, err)
	}
	if len(unfilled) == 0 {
		return nil
	}
	recordingMBIDs, err := desired.ExternalIDsFor(ctx, unfilled, ProviderRecording)
	if err != nil {
		return fmt.Errorf("recording mbids for work %d: %w", workID, err)
	}
	attached, err := desired.AttachedFiles(ctx, itemID)
	if err != nil {
		return fmt.Errorf("attached files for work %d: %w", workID, err)
	}
	// A file already on a track is no candidate for another: "Mercy" moved to an unfilled "Mercy (acoustic)" (2026-10-21).
	candidates = slices.DeleteFunc(slices.Clone(candidates), func(file TrackFile) bool { return attached[file.MediaObjectID] })
	every, err := desired.AllParts(ctx, workID)
	if err != nil {
		return fmt.Errorf("parts of work %d: %w", workID, err)
	}
	cuts := map[string]int{}
	for _, part := range every {
		cuts[catalogueKey(part.Title.String)]++
	}
	parts := make([]Part, len(unfilled))
	for index, part := range unfilled {
		parts[index] = Part{
			PartID: part.ID, MediaRef: part.MediaRef, Title: part.Title.String,
			RecordingMBID: recordingMBIDs[part.ID], OtherCut: cuts[catalogueKey(part.Title.String)] > 1,
		}
	}

	var aligned []library.AlignedFile
	for _, alignedPart := range Align(parts, candidates).Parts {
		if alignedPart.File != nil {
			aligned = append(aligned, library.AlignedFile{
				MediaObjectID: alignedPart.File.MediaObjectID, MediaRef: alignedPart.Part.MediaRef,
			})
		}
	}
	if len(aligned) == 0 {
		return nil
	}
	return desired.RecordAlignment(ctx, itemID, workID, aligned, now)
}

// tagSourceFor answers the chain's tag lookups from what the scan already probed --
// ADR-28/ADR-30's "one ffprobe invocation per file, not per identifier".
func tagSourceFor(root settings.RootFolder, observed []scan.Observed) Resolved {
	probes := make([]mediatool.Probe, len(observed))
	for index, one := range observed {
		probes[index] = one.Probe
	}
	return Resolved{
		Tags: NewBatchTags(probes),
		Path: func(file model.FileRef) (string, bool) { return path.Join(root.Path, file.RelPath), true },
	}
}

// newWorkIdentity names a work from the album tag, falling back to the directory; matchedWorkIdentity names it after the MusicBrainz release group, not a folder such as "Ripped/CD01".
func matchedWorkIdentity(observed scan.Observed, group musicbrainz.ReleaseGroup) library.WorkIdentity {
	identity := newWorkIdentity(observed)
	if group.Title != "" {
		identity.CanonicalTitle, identity.SortTitle = group.Title, library.SortTitle(group.Title)
	}
	identity.Subtype = group.PrimaryType
	return identity
}

func newWorkIdentity(observed scan.Observed) library.WorkIdentity {
	title := observed.Probe.Tags.First("album")
	if title == "" {
		title = albumTitleFallback(observed.File.RelPath)
	}
	return library.WorkIdentity{MediaType: "music", CanonicalTitle: title, SortTitle: library.SortTitle(title)}
}

// newEditionLink makes a placeholder edition (kind unknown, label = release MBID) because an MBID never collides with a real label under UNIQUE(work_id, kind, label).
func newEditionLink(observed scan.Observed) *library.EditionLink {
	release := ReadMBIDs(observed.Probe.Tags).Release
	if release == "" {
		return nil
	}
	return &library.EditionLink{
		Provider: ProviderRelease, ExternalID: release, Confidence: 1.0,
		Edition: library.EditionIdentity{Kind: "unknown", Label: release},
	}
}
