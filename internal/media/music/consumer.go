package music

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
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
}

// CategoryFinder resolves the category for discovery when nothing is configured (a subscription has no root to inherit from), including a by-id lookup preferred when recorded.
type CategoryFinder interface {
	Categories
	CategoryForMediaType(mediaType string) (settings.Category, bool)
}

// Consumer records what a scan found: media_object and library_path rows, the identified work or a manual-identification queue entry (F29), and, when configured, desired items with per-track alignment (section 19.6); it implements scan.Consumer.
type Consumer struct {
	fsys         fsx.FS
	physical     library.Physical
	identity     library.Identity
	unidentified library.Unidentified
	attempts     *library.Attempts
	matcher      Matcher
	videos       VideoLookup
	clock        clock.Clock
	logger       *slog.Logger

	// desired, categories and defaultProfileID are optional together: unset means identification without discovery, never a panic.
	desired          *library.Desired
	people           *library.People
	categories       Categories
	defaultProfileID int64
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
	return Consumer{
		fsys: config.FS, physical: config.Physical, identity: config.Identity,
		unidentified: config.Unidentified, attempts: config.Attempts, matcher: matcher, videos: config.Videos,
		clock: config.Clock, logger: logger,
		desired: config.Desired, categories: config.Categories, defaultProfileID: config.DefaultProfileID,
		people: config.People,
	}
}

// Observe reads each file's bytes once before any transaction (Invariant 2): hashes, one registration transaction, the pure chain, then one recording transaction; a failure resumes idempotently from the un-advanced cursor.
func (c Consumer) Observe(
	ctx context.Context, root settings.RootFolder, categoryID int64, batch []scan.Observed,
) error {
	// Every lookup the scan makes follows the library's own provider order.
	ctx = musicbrainz.ForLibrary(ctx, categoryID)
	readable := make([]scan.Observed, 0, len(batch))
	for _, observed := range batch {
		if observed.Probe.Err == nil {
			readable = append(readable, observed)
		}
	}
	readable, videos := splitVideos(readable)
	if err := c.observeVideos(ctx, root, categoryID, videos); err != nil {
		return err
	}
	if len(readable) == 0 {
		return nil
	}

	readable, mediaObjectIDs, err := c.register(ctx, root, readable)
	if err != nil || len(readable) == 0 {
		return err
	}
	now := c.clock.Now()
	if err := c.recordClaimedAttributes(ctx, readable, mediaObjectIDs); err != nil {
		return fmt.Errorf("music: %w", err)
	}
	c.changeFileDates(root, categoryID, readable)

	// A person's identification always wins: those files are registered, never identified again.
	readable, mediaObjectIDs, err = c.withoutManual(ctx, readable, mediaObjectIDs)
	if err != nil {
		return fmt.Errorf("music: %w", err)
	}
	if len(readable) == 0 {
		return nil
	}

	for _, unit := range c.units(categoryID, readable, mediaObjectIDs) {
		unit.root, unit.categoryID, unit.at = root, categoryID, now.Unix()
		if err := c.recordUnit(ctx, unit); err != nil {
			return err
		}
	}
	return nil
}

// units groups a batch's files into the units the Matcher answers, in batch order: a folder's files together.
func (c Consumer) units(categoryID int64, observed []scan.Observed, mediaObjectIDs []int64) []inPlaceRequest {
	var units []inPlaceRequest
	byKey := map[string]int{}
	for index, one := range observed {
		key := c.matcher.UnitOf(categoryID, one.File.RelPath)
		at, seen := byKey[key]
		if !seen {
			at = len(units)
			byKey[key] = at
			units = append(units, inPlaceRequest{})
		}
		units[at].observed = append(units[at].observed, one)
		units[at].mediaObjectIDs = append(units[at].mediaObjectIDs, mediaObjectIDs[index])
	}
	return units
}

// recordUnit asks the Matcher what a unit's files are and records its answer: works, the queue, attempts, wanting.
func (c Consumer) recordUnit(ctx context.Context, unit inPlaceRequest) error {
	out := c.matcher.matchInPlace(ctx, unit)
	links, trackFiles, queued, resolved := out.links, out.trackFiles, out.queued, out.resolved
	for i, index := range out.queuedIndexes {
		queued[i].ProviderUnavailable = out.unanswered[index]
	}
	if c.attempts != nil {
		if err := c.attempts.Record(ctx, out.attempts()); err != nil {
			return fmt.Errorf("music: %w", err)
		}
	}
	workIDs, err := c.identity.ResolveWorks(ctx, c.clock.Now(), links)
	if err != nil {
		return fmt.Errorf("music: %w", err)
	}
	if err := c.unidentified.Record(ctx, queued); err != nil {
		return fmt.Errorf("music: %w", err)
	}
	// A file that resolves this sweep may have been queued by an earlier one: clearing is a no-op otherwise.
	if err := c.unidentified.Clear(ctx, resolved); err != nil {
		return fmt.Errorf("music: %w", err)
	}
	if err := c.discoverWanted(ctx, unit.categoryID, workIDs, trackFiles); err != nil {
		return fmt.Errorf("music: %w", err)
	}
	if err := c.settleUnverified(ctx, links, workIDs, out.unverifiedArtist, resolved); err != nil {
		return fmt.Errorf("music: %w", err)
	}
	c.logger.Info("scan batch recorded",
		slog.Int64("root_folder_id", unit.root.ID), slog.Int("files", len(unit.observed)),
		slog.Int("identified", len(resolved)), slog.Int("queued", len(queued)), slog.Int("unverified", len(links)-len(resolved)))
	return nil
}

// register hashes the readable files and records them as media objects; a file that vanished since the scan is left for the next one.
func (c Consumer) register(ctx context.Context, root settings.RootFolder, readable []scan.Observed) ([]scan.Observed, []int64, error) {
	now := c.clock.Now()
	files := make([]library.PhysicalFile, 0, len(readable))
	kept := readable[:0:0]
	for _, observed := range readable {
		absolute := path.Join(root.Path, observed.File.RelPath)
		hash, err := library.QuickHash(c.fsys, absolute, observed.File.SizeBytes)
		if library.FileVanished(err) {
			c.logger.Debug("file gone or shorter than scanned; left for the next scan", slog.String("path", observed.File.RelPath), slog.Any("error", err))
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("music: %w", err)
		}
		kept = append(kept, observed)
		files = append(files, library.PhysicalFile{
			RelPath: observed.File.RelPath, SizeBytes: observed.File.SizeBytes,
			QuickHash: hash, FirstSeenAt: now,
		})
	}
	if len(kept) == 0 {
		return nil, nil, nil
	}
	registered, err := c.physical.RegisterBatch(ctx, root.ID, files)
	if err != nil {
		return nil, nil, fmt.Errorf("music: %w", err)
	}
	mediaObjectIDs := make([]int64, len(registered))
	for index, file := range registered {
		mediaObjectIDs[index] = file.MediaObjectID
	}
	return kept, mediaObjectIDs, nil
}

// settleUnverified keeps a new unverified album unmonitored with its artist credited (D6), and takes
// files identified this sweep off any unverified album they were on.
func (c Consumer) settleUnverified(
	ctx context.Context, links []library.WorkLink, workIDs []int64, artist string, resolved []int64,
) error {
	settled := map[int64]bool{}
	for index, link := range links {
		workID := workIDs[index]
		if link.Provider != ProviderLocalAlbum || settled[workID] {
			continue
		}
		settled[workID] = true
		if err := c.unmonitorWork(ctx, workID); err != nil {
			return err
		}
		if artist != "" && c.people != nil {
			personID, err := c.people.ResolveFolderArtist(ctx, c.clock.Now(), ProviderLocalArtist, artist)
			if err != nil {
				return err
			}
			if err := c.people.AddLeadCredit(ctx, workID, personID, CreditRoleArtist); err != nil {
				return err
			}
		}
	}
	if len(resolved) == 0 {
		return nil
	}
	if present, err := c.identity.AnyUnverified(ctx); err != nil || !present {
		return err
	}
	deleted, err := c.identity.LeaveUnverified(ctx, resolved)
	if len(deleted) > 0 {
		c.logger.Info("unverified albums removed: their last files were identified", slog.Any("titles", deleted))
	}
	return err
}

func (c Consumer) unmonitorWork(ctx context.Context, workID int64) error {
	if c.desired == nil {
		return nil
	}
	items, err := c.desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := c.desired.SetItemMonitored(ctx, item.ID, false); err != nil {
			return err
		}
	}
	return nil
}

// discoverWanted (section 19.6) ensures each resolved work's album-level SET item and aligns this batch's files; an unenriched work keeps required_count unknown. Skipped without Desired/Categories or with categoryID 0.
func (c Consumer) discoverWanted(ctx context.Context, categoryID int64, workIDs []int64, trackFiles []TrackFile) error {
	if c.desired == nil || c.categories == nil || categoryID == 0 {
		return nil
	}
	byWork := make(map[int64][]TrackFile)
	for index, workID := range workIDs {
		byWork[workID] = append(byWork[workID], trackFiles[index])
	}
	for workID, candidates := range byWork {
		if err := DiscoverWanted(
			ctx, c.desired, c.categories, c.clock, c.defaultProfileID, categoryID, workID, candidates,
		); err != nil {
			return err
		}
	}
	return nil
}

// DiscoverWanted is section 19.6's discovery shared with import commit so there is one policy, not two; an unenriched tracklist is aligned later from recorded claims. A no-op without desired/categories, category 0, or monitor_discovered=none.
func DiscoverWanted(
	ctx context.Context, desired *library.Desired, categories Categories, cl clock.Clock,
	defaultProfileID, categoryID, workID int64, candidates []TrackFile,
) error {
	if desired == nil || categories == nil || categoryID == 0 {
		return nil
	}
	category, found := categories.Category(categoryID)
	if !found || category.MonitorDiscovered == settings.MonitorDiscoveredNone {
		return nil
	}
	profileID := defaultProfileID
	if category.QualityProfileID != nil {
		profileID = *category.QualityProfileID
	}
	monitored := category.MonitorDiscovered == settings.MonitorDiscoveredMonitored
	now := cl.Now().Unix()

	item, err := desired.EnsureAlbumItem(ctx, library.AlbumRequest{
		WorkID: workID, CategoryID: categoryID, ProfileID: profileID, Monitored: monitored,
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
	parts := make([]Part, len(unfilled))
	for index, part := range unfilled {
		parts[index] = Part{
			PartID: part.ID, MediaRef: part.MediaRef, Title: part.Title.String,
			RecordingMBID: recordingMBIDs[part.ID],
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

func (c Consumer) withoutManual(
	ctx context.Context, observed []scan.Observed, mediaObjectIDs []int64,
) ([]scan.Observed, []int64, error) {
	manual, err := c.unidentified.ManuallyIdentified(ctx, mediaObjectIDs)
	if err != nil || len(manual) == 0 {
		return observed, mediaObjectIDs, err
	}
	keptObserved := make([]scan.Observed, 0, len(observed))
	keptIDs := make([]int64, 0, len(mediaObjectIDs))
	for index, id := range mediaObjectIDs {
		if !manual[id] {
			keptObserved = append(keptObserved, observed[index])
			keptIDs = append(keptIDs, id)
		}
	}
	return keptObserved, keptIDs, nil
}

// changeFileDates is a library's "Change File Date" at rescan (Sonarr's): each file's date becomes
// its release date. Never on a root Solarr may not write to (Invariant 69); a failure is logged.
func (c Consumer) changeFileDates(root settings.RootFolder, categoryID int64, batch []scan.Observed) {
	if root.ReadOnly || !root.Writable || c.categories == nil {
		return
	}
	category, found := c.categories.Category(categoryID)
	if !found || category.FileManagement.ChangeFileDate != settings.FileDateReleaseDate {
		return
	}
	for _, observed := range batch {
		released, ok := parseReleaseDate(observed.Probe.Tags.First("date", "originaldate", "year"))
		if !ok || observed.File.ModTime.Equal(released) {
			continue
		}
		absolute := path.Join(root.Path, observed.File.RelPath)
		if err := c.fsys.Chtimes(absolute, released); err != nil {
			c.logger.Warn("file date not changed", slog.String("path", absolute), slog.Any("error", err))
		}
	}
}
