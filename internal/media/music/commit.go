package music

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/quality"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// PlacementRoots is what choosing a root folder needs of the libraries.
type PlacementRoots = placer.Roots

// PlacementAffinity is what keeping an artist's albums in one root folder needs of the settings.
type PlacementAffinity = placer.Affinity

// Committer is ADR-48's COMMIT: place each decided file, register it, resolve its work/edition and attach it to uncovered parts; it trusts the Identification given.
type Committer struct {
	fsys             fsx.FS
	roots            PlacementRoots
	affinity         PlacementAffinity
	physical         library.Physical
	probe            func(ctx context.Context, absPath string) (mediatool.Measured, bool)
	identity         library.Identity
	desired          *library.Desired
	categories       Categories
	blockedContent   BlockedContent
	clock            clock.Clock
	defaultProfileID int64
	transferLadder   TransferLadder
	preferred        NameReader
	renameOnImport   RenameOnImport
	extraFiles       ExtraFiles
	groupID          GroupID
	people           *library.People
	snapshot         func() *settings.Snapshot
	videoReader      library.SeriesReader
	logger           *slog.Logger
	// placer is the placing every media type shares: root, blocked content, transfer, finish, extras and take-back.
	placer placer.Placer
}

// TransferLadder answers the ordered transfer methods, read per commit so a settings change needs no restart; nil or empty means mover.DefaultLadder.
type TransferLadder func() []mover.PlaceMethod

// RenameOnImport answers whether a committed file is named by the template
// or keeps the name it arrived with, read per commit for the same reason
// TransferLadder is. A nil func means renaming, the shipped default.
type RenameOnImport func() bool

// ExtraFiles answers the extensions to bring along with the tracks into a library (Lidarr's "Import Extra Files"),
// read per commit; nil or empty means none.
type ExtraFiles func(categoryID int64) []string

// GroupID resolves a group name for a library's "chown group"; nil accepts only numbers.
type GroupID func(name string) (int, error)

// BlockedContent is the ADR-53 part 2 check, narrowed to an interface so tests can fake it.
type BlockedContent interface {
	FindByHash(ctx context.Context, oshash, quickHash string, now int64) ([]library.BlockedContent, error)
}

// CommitterConfig is what a Committer needs. Every field is required except
// DefaultProfileID, which follows DiscoverWanted's own "used only when the
// category has no quality profile of its own configured yet" (todo 4.3's gap).
type CommitterConfig struct {
	FS               fsx.FS
	Roots            PlacementRoots
	Affinity         PlacementAffinity
	Physical         library.Physical
	Identity         library.Identity
	Desired          *library.Desired
	Categories       Categories
	BlockedContent   BlockedContent
	Clock            clock.Clock
	DefaultProfileID int64
	TransferLadder   TransferLadder
	// Preferred, optional, names the files of a library that wants other than the original names.
	Preferred      NameReader
	RenameOnImport RenameOnImport
	ExtraFiles     ExtraFiles
	GroupID        GroupID
	// People credits an unverified album's artist (D6); optional.
	People *library.People
	// Snapshot judges a file landing on a track the album holds against the owned one; nil places it unjudged.
	Snapshot func() *settings.Snapshot
	// VideoReader reads the files a video work holds, so an arriving one is judged against them; the zero value places it unjudged.
	VideoReader library.SeriesReader
	// Logger says what was kept despite a failure; optional.
	Logger *slog.Logger
	// Probe measures an arriving file for the names that say what it is; optional.
	Probe func(ctx context.Context, absPath string) (mediatool.Measured, bool)
}

// NewCommitter builds one.
func NewCommitter(config CommitterConfig) Committer {
	logger := config.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return Committer{
		fsys: config.FS, roots: config.Roots, affinity: config.Affinity, physical: config.Physical,
		identity: config.Identity, desired: config.Desired, categories: config.Categories,
		blockedContent: config.BlockedContent, clock: config.Clock,
		defaultProfileID: config.DefaultProfileID, transferLadder: config.TransferLadder, preferred: config.Preferred,
		renameOnImport: config.RenameOnImport, extraFiles: config.ExtraFiles, groupID: config.GroupID, people: config.People,
		snapshot: config.Snapshot, videoReader: config.VideoReader, logger: logger, probe: config.Probe,
		placer: placer.New(placer.Config{
			FS: config.FS, Roots: config.Roots, Affinity: config.Affinity, Identity: config.Identity, Blocked: config.BlockedContent,
			Clock: config.Clock, Logger: logger, TransferLadder: config.TransferLadder, GroupID: config.GroupID,
		}),
	}
}

// Placed is what CommitUnit resolved and placed, so a revert knows exactly which rows it owns (ADR-48).
type Placed struct {
	WorkID         int64
	WorkCreated    bool
	EditionID      *int64
	EditionCreated bool
	MediaObjectIDs []int64
	// SourceRels are the unit's media that were placed; a file no better than the one held is left out.
	SourceRels []string
	// LibraryPathIDs parallels MediaObjectIDs: the path this unit created, since quick-hash dedupe may share an object, and a revert must undo only its own path.
	LibraryPathIDs []int64
	// PathWarnings are naming's non-fatal notices keyed by MediaObjectID; COMMIT has no preview step, so they are only logged.
	PathWarnings map[int64][]string
	// TransferMethods parallels MediaObjectIDs: which rung placed each file, recorded because a reflink and a copy look identical on disk.
	TransferMethods []mover.PlaceMethod
	// RootFolderID is where the unit was placed; Extras are paths under it.
	RootFolderID int64
	// Extras are the extra files placed beside the tracks, relative to the root folder.
	Extras []string
	// ExtrasSkipped explains each extra file that was not placed, for the log.
	ExtrasSkipped []string
}

// TransferMethodNames answers TransferMethods as plain strings, so a caller
// can persist them without taking a dependency on the mover for a conversion.
func (p Placed) TransferMethodNames() []string {
	if len(p.TransferMethods) == 0 {
		return nil
	}
	names := make([]string, len(p.TransferMethods))
	for index, method := range p.TransferMethods {
		names[index] = string(method)
	}
	return names
}

// ErrNoPlacement is no root folder in the category qualifies, so the unit stays decided but unplaced for a retry (section 11.7).
var ErrNoPlacement = media.ErrNoPlacement

// ErrBlockedContent is a quick hash matched blocked_content (ADR-53); the message starts with model.ReasonBlockedContent so callers can record the reason.
var ErrBlockedContent = media.ErrBlockedContent

// errNoExternalID is a genuine caller error (no current identifier produces it); refuse loudly rather than key a work on an empty id pair.
var errNoExternalID = errors.New("music: identification has no external id to resolve a work by")

// AlbumPlacement is what album matching decided for a unit: the release it matched, how many
// discs that release spans, and which track each file is, keyed by the file's own RelPath.
type AlbumPlacement struct {
	ReleaseMBID string
	// AlbumTitle and ArtistName are the album's as MusicBrainz spells them and ReleaseYear is the release's, else the
	// album's: what enrichment names it by, so the import's path stays the library's own.
	AlbumTitle  string
	ArtistName  string
	ReleaseYear *int64
	// ArtistMbID and AlbumDisambiguation are what names take beyond the titles; empty when the match did not say.
	ArtistMbID          string
	AlbumDisambiguation string
	DiscCount           int
	Tracks              map[string]ReleaseTrack
}

// PlacementOf is the album decision as a unit's placement; nil unless an album was identified.
func PlacementOf(decision AlbumDecision, relPaths []string) *AlbumPlacement {
	if decision.Best == nil {
		return nil
	}
	matched := decision.Best.Candidate
	placement := &AlbumPlacement{
		ReleaseMBID:         matched.Release.MBID,
		AlbumTitle:          cmp.Or(matched.ReleaseGroup.Title, matched.Release.Title),
		ArtistName:          matched.ArtistCredit,
		ReleaseYear:         cmp.Or(parseYear(matched.Release.Date), parseYear(matched.ReleaseGroup.FirstReleaseDate)),
		AlbumDisambiguation: matched.ReleaseGroup.Disambiguation,
		DiscCount:           len(matched.Release.Media),
		Tracks:              make(map[string]ReleaseTrack, len(relPaths)),
	}
	if credits := matched.ReleaseGroup.ArtistCredit; len(credits) > 0 {
		placement.ArtistMbID = credits[0].MBID
	}
	for index, relPath := range relPaths {
		if index < len(decision.Best.Tracks) && decision.Best.Tracks[index] != nil {
			placement.Tracks[relPath] = *decision.Best.Tracks[index]
		}
	}
	return placement
}

// trackOf is the file as album matching placed it, or as its own tags claim when it matched no track.
func (p *AlbumPlacement) trackOf(relPath string, tags mediatool.Tags) (TrackFile, int) {
	claimed := ReadTrackFile(0, relPath, tags)
	if claimed.Title == "" {
		// Untagged files would all be named alike and collide.
		claimed.Title = strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	}
	if p == nil {
		return claimed, 0
	}
	matched, found := p.Tracks[relPath]
	if !found {
		return claimed, p.DiscCount
	}
	claimed.Disc, claimed.Track, claimed.RecordingMBID = matched.Disc, matched.Position, matched.RecordingMBID
	if matched.Title != "" {
		claimed.Title = matched.Title
	}
	return claimed, p.DiscCount
}

// CommitUnit places unit (found under sourceRoot by inspect.Run) into categoryID's own
// library, from each file's own tags. best is the unit's DECIDE-cleared Identification;
// tags is the Resolved batch IDENTIFY already probed (ADR-48's own speed rule).
func (c Committer) CommitUnit(
	ctx context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, tags Resolved, categoryID int64,
) (Placed, error) {
	return c.CommitMatchedUnit(ctx, sourceRoot, unit, best, tags, categoryID, nil, nil, "", "")
}

// CommitMatchedUnit is CommitUnit knowing the album match, which is recorded as the edition (nil falls back to the files'
// tags), the transfer ladder for this unit (nil keeps the configured one), what the download was named and what a new
// album is monitored for (a batch.Monitor value, "" for the library's own choice).
func (c Committer) CommitMatchedUnit(
	ctx context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, tags Resolved,
	categoryID int64, matched *AlbumPlacement, ladder []string, releaseTitle, monitor string,
) (Placed, error) {
	if best.ExternalID == nil {
		return Placed{}, fmt.Errorf("music: commit unit %q: %w", unit.Directory, errNoExternalID)
	}
	if len(unit.Media) == 0 {
		return Placed{}, fmt.Errorf("music: commit unit %q: no media files", unit.Directory)
	}
	judged, err := c.refuseWorse(ctx, unit, best, tags, categoryID, matched, releaseTitle)
	if err != nil {
		return Placed{}, fmt.Errorf("music: commit unit %q: %w", unit.Directory, err)
	}
	if len(judged.unit.Media) == 0 {
		return Placed{}, &batch.RejectedError{MediaType: "music", Rejections: judged.rejections}
	}
	unit = judged.unit

	totalBytes := unitBytes(unit)
	// Its message is the import_unit reason itself (BLOCKED_CONTENT: ...), so it is not wrapped.
	quickHashes, err := c.placer.CheckBlocked(ctx, sourceRoot, placerFiles(unit))
	if err != nil {
		return Placed{}, err
	}

	named, err := c.nameUnit(ctx, sourceRoot, unit, best, tags, matched)
	if err != nil {
		return Placed{}, err
	}
	work, edition, artist, year, knownWorkID := named.work, named.edition, named.artist, named.year, named.knownWorkID

	// A known album keeps to the root its files are on, then its artist's.
	destRoot, err := c.placer.ChooseRoot(ctx, categoryID, knownWorkID, artistAffinityKey(artist), totalBytes)
	if err != nil {
		return Placed{}, fmt.Errorf("music: place unit %q: %w", unit.Directory, err)
	}
	// ENSURE before PLACE, as every type does: the album and its edition exist before a file is placed, and a unit that
	// places nothing gives back what it created.
	ensuredWork, err := works.Ensure{Identity: c.identity, Clock: c.clock}.Files(ctx, []works.EnsureFile{{
		Work: batch.FileWork{External: *best.ExternalID, Work: work, Edition: edition},
	}})
	if err != nil {
		return Placed{}, fmt.Errorf("music: resolve identity for unit %q: %w", unit.Directory, err)
	}
	created := ensuredWork[0]
	now := c.clock.Now()
	methods := c.placer.Methods(ladder)

	names, fileManagement := c.namesFor(categoryID)

	destRelPaths := make([]string, len(unit.Media))
	files := make([]library.PhysicalFile, len(unit.Media))
	trackFiles := make([]TrackFile, len(unit.Media))
	pathWarnings := make([][]string, len(unit.Media))
	transferMethods := make([]mover.PlaceMethod, len(unit.Media))
	var placedSoFar []placer.Placed
	var registered []library.RegisteredFile
	// A unit that fails part-way takes back what it placed, rather than leaving files nothing tracks.
	undo := func(err error) (Placed, error) {
		undone := errors.Join(err, c.placer.Undo(placedSoFar), c.physical.Unregister(context.WithoutCancel(ctx), registered))
		return Placed{}, errors.Join(undone, c.releaseCreated(context.WithoutCancel(ctx), created))
	}
	// Unmatched, the files' own disc tags are all there is: two discs named as one would collide on their track numbers.
	claimedDiscs := 0
	if matched == nil {
		for _, media := range unit.Media {
			if fileTags, err := tags.TagsFor(ctx, model.FileRef{RelPath: media.RelPath}); err == nil {
				claimedDiscs = max(claimedDiscs, ReadTrackFile(0, media.RelPath, fileTags).Disc)
			}
		}
	}
	preferred, err := preferredNames(ctx, c.preferred, knownWorkID, fileManagement.Tagging.Names)
	if err != nil {
		return undo(fmt.Errorf("music: commit unit %q: %w", unit.Directory, err))
	}
	for index, media := range unit.Media {
		fileTags, err := tags.TagsFor(ctx, model.FileRef{RelPath: media.RelPath})
		if err != nil {
			return undo(fmt.Errorf("music: commit unit %q: %w", unit.Directory, err))
		}
		track, discCount := matched.trackOf(media.RelPath, fileTags)
		if matched == nil && claimedDiscs > 1 {
			discCount = claimedDiscs
		}
		namedWork, namedArtist, namedTrack := preferredNaming(preferred, work, artist, track)
		facts := c.arriving(ctx, names, path.Join(sourceRoot, media.RelPath), fileTags, named)
		destRelPath, warnings, err := importRelPath(names, namedWork, namedArtist, facts, year, namedTrack, discCount, media.RelPath)
		if err != nil {
			return undo(fmt.Errorf("music: commit unit %q: %w", unit.Directory, err))
		}
		pathWarnings[index] = warnings
		// A copy tagged like its original is named like it: it lands beside, never over it.
		if judged.replacing[media.RelPath] || slices.Contains(destRelPaths[:index], destRelPath) {
			// An upgrade lands beside the file it replaces; the cutoff check after the import recycles the loser.
			destRelPath = c.placer.FreeName(destRoot.Path, destRelPath)
		} else if destRelPath, err = c.placer.Destination(ctx, destRoot.Path, destRelPath, path.Join(sourceRoot, media.RelPath), media.SizeBytes); err != nil {
			return undo(fmt.Errorf("music: commit unit %q: %w", unit.Directory, err))
		}

		sourceAbs := path.Join(sourceRoot, media.RelPath)
		destAbs := path.Join(destRoot.Path, destRelPath)
		method, err := mover.PlaceOneOnDisk(ctx, c.fsys, sourceAbs, destAbs, media.SizeBytes, methods)
		if err != nil {
			return undo(fmt.Errorf("music: place %q: %w", media.RelPath, err))
		}
		placedSoFar = append(placedSoFar, placer.Placed{Source: sourceAbs, Dest: destAbs, Rel: destRelPath, Size: media.SizeBytes, Method: method})
		if method != mover.PlaceSymlink {
			// A symlink's bytes are the source's; a hardlink's are shared, as in Sonarr.
			pathWarnings[index] = append(pathWarnings[index], c.placer.Finish(destRoot, destAbs, fileManagement, releaseDateOf(fileTags))...)
		}
		transferMethods[index] = method
		destRelPaths[index] = destRelPath
		files[index] = library.PhysicalFile{
			RelPath: destRelPath, SizeBytes: media.SizeBytes, QuickHash: quickHashes[index], FirstSeenAt: now,
			Separate: placer.CopiesOnly(ladder),
		}
		trackFiles[index] = track
	}

	registered, err = c.physical.RegisterBatch(ctx, destRoot.ID, files)
	if err != nil {
		return undo(fmt.Errorf("music: register placed files for unit %q: %w", unit.Directory, err))
	}
	mediaObjectIDs := make([]int64, len(registered))
	libraryPathIDs := make([]int64, len(registered))
	var pathWarningsByObject map[int64][]string
	for index, file := range registered {
		mediaObjectIDs[index] = file.MediaObjectID
		libraryPathIDs[index] = file.LibraryPathID
		trackFiles[index].MediaObjectID = file.MediaObjectID
		if len(pathWarnings[index]) > 0 {
			if pathWarningsByObject == nil {
				pathWarningsByObject = make(map[int64][]string)
			}
			pathWarningsByObject[file.MediaObjectID] = pathWarnings[index]
		}
	}

	// One link per placed file, as a scan links them: a later rescan then knows every file is this
	// work's, even before its tracklist exists (found live 2026-09-29: 13 of 14 were left unlinked).
	ensured := make([]works.EnsureFile, len(mediaObjectIDs))
	for index, mediaObjectID := range mediaObjectIDs {
		ensured[index] = works.EnsureFile{
			MediaObjectID: mediaObjectID, RootFolderID: destRoot.ID,
			Work: batch.FileWork{External: *best.ExternalID, Work: work, Edition: edition},
		}
	}
	resolutions, err := works.Ensure{Identity: c.identity, Clock: c.clock}.Files(ctx, ensured)
	if err != nil {
		return undo(fmt.Errorf("music: resolve identity for unit %q: %w", unit.Directory, err))
	}
	resolution := resolutions[0]
	resolution.WorkCreated, resolution.EditionCreated = created.WorkCreated, created.EditionCreated

	if err := discoverWanted(
		ctx, c.desired, c.categories, c.clock, c.defaultProfileID, categoryID, resolution.WorkID, trackFiles, monitor,
	); err != nil {
		// The files are placed and linked; the next scan finds the wanted parts again.
		c.logger.Warn("wanted parts of a placed album not discovered", slog.String("unit", unit.Directory), slog.Any("error", err))
	}

	var extensions []string
	if c.extraFiles != nil {
		extensions = c.extraFiles(categoryID)
	}
	owners := make([]placer.Owner, len(unit.Media))
	sourceRels := make([]string, len(unit.Media))
	for index, media := range unit.Media {
		sourceRels[index] = media.RelPath
		owners[index] = placer.Owner{SourceRel: media.RelPath, DestRel: destRelPaths[index]}
	}
	// Lidarr's "Import Extra Files": an album-wide file (a cue sheet) goes to the album's folder too.
	placedExtras, extrasSkipped, _ := c.placer.Extras(ctx, placer.ExtraFiles{Extensions: extensions, Folder: true}, sourceRoot, destRoot, unit.Other, owners, methods)
	extras := make([]string, len(placedExtras))
	for index, extra := range placedExtras {
		extras[index] = extra.RelPath
	}

	return Placed{
		WorkID: resolution.WorkID, WorkCreated: resolution.WorkCreated,
		EditionID: resolution.EditionID, EditionCreated: resolution.EditionCreated,
		MediaObjectIDs: mediaObjectIDs, LibraryPathIDs: libraryPathIDs,
		PathWarnings: pathWarningsByObject, TransferMethods: transferMethods,
		RootFolderID: destRoot.ID, Extras: extras, ExtrasSkipped: extrasSkipped, SourceRels: sourceRels,
	}, nil
}

// releaseCreated gives back the album and edition a unit created and placed nothing into.
func (c Committer) releaseCreated(ctx context.Context, created library.WorkResolution) error {
	if created.WorkCreated {
		_, err := c.identity.ReleaseUnplacedWork(ctx, created.WorkID)
		return err
	}
	if created.EditionCreated && created.EditionID != nil {
		_, err := c.identity.ReleaseUnplacedEdition(ctx, *created.EditionID)
		return err
	}
	return nil
}

// placerFiles are the unit's media files as the blocked-content check reads them.
func placerFiles(unit inspect.Unit) []placer.File {
	files := make([]placer.File, len(unit.Media))
	for index, media := range unit.Media {
		files[index] = placer.File{RelPath: media.RelPath, SizeBytes: media.SizeBytes}
	}
	return files
}

// pathStem is a path without its extension, compared case-insensitively.
func pathStem(relPath string) string {
	return strings.ToLower(strings.TrimSuffix(relPath, path.Ext(relPath)))
}

// releaseDateOf is the day a track's tags say it was released, zero when they do not.
func releaseDateOf(tags mediatool.Tags) time.Time {
	released, _ := parseReleaseDate(tags.First("date", "originaldate", "year"))
	return released
}

// PermissionsFor turns a library's settings into modes and a group id, -1 when no group is set.
func PermissionsFor(fileManagement settings.FileManagement, groupID GroupID) (mover.Permissions, error) {
	return mover.PermissionsOf(fileManagement.FolderMode(), fileManagement.FileMode(), fileManagement.ChownGroup, groupID)
}

// parseReleaseDate reads a tag's 1997, 1997-06 or 1997-06-16 as midnight UTC on that day.
func parseReleaseDate(value string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if len(value) >= len(layout) {
			if parsed, err := time.Parse(layout, value[:len(layout)]); err == nil {
				return parsed, true
			}
		}
	}
	return time.Time{}, false
}

// artistAffinityKey builds section 11.7's lowercased, trimmed artist key (same as pack grouping); empty means affinity does not apply.
func artistAffinityKey(artist string) string {
	key := strings.ToLower(strings.TrimSpace(artist))
	if key == "" {
		return ""
	}
	return "artist:" + key
}

// unitWorkIdentity names the work to create, with newWorkIdentity's tag-first, directory-fallback rule read from the unit's first file.
func unitWorkIdentity(sourceRoot string, unit inspect.Unit, tags mediatool.Tags) library.WorkIdentity {
	title := tags.First("album")
	if title == "" {
		_, title = folderNames(sourceRoot, unit.Directory)
	}
	// A box set's discs share one album: "Title (Disc 2)" names the disc, not another album.
	title, _ = StripDiscSuffix(title)
	return library.WorkIdentity{MediaType: "music", CanonicalTitle: title, SortTitle: library.SortTitle(title)}
}

// releaseEditionLink is the placeholder edition for a release album matching chose, the same
// shape unitEditionLink builds from a tag (enrichment refines it into the real edition).
func releaseEditionLink(releaseMBID string, confidence float64) *library.EditionLink {
	return &library.EditionLink{
		Provider: releaseProvider(releaseMBID), ExternalID: releaseMBID, Confidence: confidence,
		Edition: library.EditionIdentity{Kind: "unknown", Label: releaseMBID},
	}
}

// unitEditionLink is newEditionLink, read from a unit's representative tags
// instead of one scan.Observed.
func unitEditionLink(tags mediatool.Tags) *library.EditionLink {
	release := ReadMBIDs(tags).Release
	if release == "" {
		return nil
	}
	return &library.EditionLink{
		Provider: ProviderRelease, ExternalID: release, Confidence: 1.0,
		Edition: library.EditionIdentity{Kind: "unknown", Label: release},
	}
}

// preferredNaming is what a file's path is named from; what is recorded about it keeps its own names.
func preferredNaming(names library.PreferredNames, work library.WorkIdentity, artist string, track TrackFile) (library.WorkIdentity, string, TrackFile) {
	if names.Album != "" {
		work.CanonicalTitle, work.SortTitle = names.Album, library.SortTitle(names.Album)
	}
	track.Title = cmp.Or(names.Tracks[track.RecordingMBID], track.Title)
	return work, cmp.Or(names.Artist, artist), track
}

// arriving is what only the file itself says of its name: who it credits and, measured, what it is.
func (c Committer) arriving(ctx context.Context, names Naming, sourceAbs string, tags mediatool.Tags, named unitNaming) TrackNaming {
	facts := TrackNaming{
		TrackArtistName: tags.First("artist"), ArtistDisambiguation: named.disambiguation, ArtistMbID: named.artistMbID,
		AlbumDisambiguation: named.albumDisambiguation,
	}
	if facts.ArtistMbID == "" {
		facts.ArtistMbID = tags.First("musicbrainz_albumartistid")
	}
	// Probing costs a subprocess a file, so only a format that says something measured pays it.
	if c.probe == nil || !names.saysMeasured() {
		return facts
	}
	if measured, ok := c.probe(ctx, sourceAbs); ok {
		facts.AudioCodec, facts.AudioBitRateKbps = measured.AudioCodec, cmp.Or(measured.AudioBitrate, measured.OverallBitrate)/1000
		facts.AudioChannels = cmp.Or(measured.ChannelLayout, strconv.Itoa(measured.Channels))
		facts.AudioBitDepth, facts.AudioSampleRate = int64(measured.BitDepth), int64(measured.SampleRate)
		facts.AudioLossless = quality.Lossless(measured.AudioCodec)
		if measured.Channels == 0 && measured.ChannelLayout == "" {
			facts.AudioChannels = ""
		}
	}
	return facts
}

// importRelPath renders one file's destination: MusicBrainz's names where album matching found the release, else tags.
func importRelPath(
	names Naming, work library.WorkIdentity, artist string, facts TrackNaming, year *int64, track TrackFile, discCount int,
	sourceRelPath string,
) (string, []string, error) {
	facts.ArtistName, facts.AlbumTitle = artist, work.CanonicalTitle
	facts.Medium, facts.Track, facts.TrackTitle = track.Disc, track.Track, track.Title
	facts.OriginalFilename = strings.TrimSuffix(path.Base(sourceRelPath), path.Ext(sourceRelPath))
	if year != nil {
		facts.ReleaseYear = int(*year)
	}
	rendered, warnings, err := names.RenderTrack(facts, discCount, sourceRelPath)
	if err != nil {
		return "", nil, fmt.Errorf("render path: %w", err)
	}
	var messages []string
	for _, w := range warnings {
		messages = append(messages, w.Message)
	}
	return rendered, messages, nil
}

// keptFileName is rename-on-import off: the template picks folders, the file keeps its arrived name, sanitised for the destination.
func keptFileName(renderedRelPath, sourceRelPath string) string {
	kept := fsx.SanitiseComponent(strings.TrimSpace(path.Base(sourceRelPath)))
	if kept == "" {
		return renderedRelPath
	}
	return path.Join(path.Dir(renderedRelPath), kept)
}

// unitBytes is the size of the unit's media.
func unitBytes(unit inspect.Unit) int64 {
	var total int64
	for _, f := range unit.Media {
		total += f.SizeBytes
	}
	return total
}

// unitNaming is what a unit's files are named and linked as.
type unitNaming struct {
	work                   library.WorkIdentity
	edition                *library.EditionLink
	artist, disambiguation string
	// artistMbID and albumDisambiguation are what a known work says beyond its names.
	artistMbID, albumDisambiguation string
	year                            *int64
	knownWorkID                     int64
}

func (c Committer) nameUnit(
	ctx context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, tags Resolved, matched *AlbumPlacement,
) (unitNaming, error) {
	representative, err := tags.TagsFor(ctx, model.FileRef{RelPath: unit.Media[0].RelPath})
	if err != nil {
		return unitNaming{}, fmt.Errorf("music: commit unit %q: %w", unit.Directory, err)
	}
	work := unitWorkIdentity(sourceRoot, unit, representative)
	edition := unitEditionLink(representative)
	if matched != nil && matched.ReleaseMBID != "" {
		// Album matching already chose the release; keeping it saves enrichment choosing a
		// second time from tags alone, which picked a 15-track edition for 17 matched files.
		edition = releaseEditionLink(matched.ReleaseMBID, best.Confidence)
	}
	artist := representative.First("albumartist", "album_artist", "artist")
	if artist == "" {
		// Without it the path lost its artist folder and the files began "- 01" (found 2026-09-30).
		artist, _ = folderNames(sourceRoot, unit.Directory)
	}
	year := parseYear(representative.First("date", "year"))
	var disambiguation string
	if matched != nil && matched.ReleaseYear != nil {
		year = matched.ReleaseYear
	}
	var artistMbID, apart string
	if matched != nil {
		artistMbID, apart = matched.ArtistMbID, matched.AlbumDisambiguation
	}
	var knownWorkID int64
	known, found, err := c.identity.KnownWork(ctx, best.ExternalID.Provider, best.ExternalID.ExternalID)
	if err != nil {
		return unitNaming{}, fmt.Errorf("music: commit unit %q: %w", unit.Directory, err)
	}
	if found {
		knownWorkID = known.WorkID
		// Tags said "HEKA" where MusicBrainz says "Heka": a known album is named canonically.
		work.CanonicalTitle, work.SortTitle = known.Title, library.SortTitle(known.Title)
		if known.ArtistName != "" {
			artist, disambiguation = known.ArtistName, known.ArtistDisambiguation
		}
		apart = cmp.Or(known.Disambiguation, apart)
		if year == nil {
			year = known.Year
		}
	} else if matched != nil && matched.AlbumTitle != "" {
		// A new album is named as enrichment will name it, or every import showed up as a rename at once.
		work.CanonicalTitle, work.SortTitle = matched.AlbumTitle, library.SortTitle(matched.AlbumTitle)
		if matched.ArtistName != "" {
			artist = matched.ArtistName
		}
	}
	return unitNaming{
		work: work, edition: edition, artist: artist, disambiguation: disambiguation, year: year, knownWorkID: knownWorkID,
		artistMbID: artistMbID, albumDisambiguation: apart,
	}, nil
}

func (c Committer) namesFor(categoryID int64) (Naming, settings.FileManagement) {
	names := NamingFor(nil)
	fileManagement := settings.DefaultFileManagement
	if category, found := c.categories.Category(categoryID); found {
		names = NamingFor(category.Naming)
		fileManagement = category.FileManagement
	}
	// The Import screen's "rename" checkbox can only turn renaming off, never override the library.
	if c.renameOnImport != nil && !c.renameOnImport() {
		names.RenameFiles = false
	}
	return names, fileManagement
}

// PlannedPath implements PlanningCommitter: the path the commit of this unit would give its first file.
func (c Committer) PlannedPath(
	ctx context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, tags Resolved,
	categoryID int64, matched *AlbumPlacement,
) (string, error) {
	if best.ExternalID == nil || len(unit.Media) == 0 {
		return "", errNoExternalID
	}
	named, err := c.nameUnit(ctx, sourceRoot, unit, best, tags, matched)
	if err != nil {
		return "", err
	}
	media := unit.Media[0]
	destRoot, err := c.placer.ChooseRoot(ctx, categoryID, named.knownWorkID, artistAffinityKey(named.artist), media.SizeBytes)
	if err != nil {
		return "", fmt.Errorf("music: plan %q: %w", media.RelPath, err)
	}
	fileTags, err := tags.TagsFor(ctx, model.FileRef{RelPath: media.RelPath})
	if err != nil {
		return "", fmt.Errorf("music: plan %q: %w", media.RelPath, err)
	}
	names, fileManagement := c.namesFor(categoryID)
	preferred, err := preferredNames(ctx, c.preferred, named.knownWorkID, fileManagement.Tagging.Names)
	if err != nil {
		return "", fmt.Errorf("music: plan %q: %w", media.RelPath, err)
	}
	track, discCount := matched.trackOf(media.RelPath, fileTags)
	namedWork, namedArtist, namedTrack := preferredNaming(preferred, named.work, named.artist, track)
	facts := c.arriving(ctx, names, path.Join(sourceRoot, media.RelPath), fileTags, named)
	destRelPath, _, err := importRelPath(names, namedWork, namedArtist, facts, named.year, namedTrack, discCount, media.RelPath)
	if err != nil {
		return "", fmt.Errorf("music: plan %q: %w", media.RelPath, err)
	}
	return path.Join(destRoot.Path, destRelPath), nil
}
