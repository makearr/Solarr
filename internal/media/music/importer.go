package music

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parse"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/identify/spokenword"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// UnitCommitter places one identified unit into the library: Committer's own shape, an interface so a test can fake it.
type UnitCommitter interface {
	CommitMatchedUnit(
		ctx context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, tags Resolved,
		categoryID int64, matched *AlbumPlacement, ladder []string, releaseTitle, monitor string,
	) (Placed, error)
}

// UnverifiedCommitter is a UnitCommitter that also moves an unverified album onto the album later chosen for it;
// nothing adds one at import any more, so only works scanned in place or imported earlier are left.
type UnverifiedCommitter interface {
	IdentifyUnverified(ctx context.Context, fromWorkID int64, best model.Identification, categoryID int64) (Placed, error)
}

// PlanningCommitter says where a commit would place a unit's first file, without placing it.
type PlanningCommitter interface {
	PlannedPath(ctx context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, tags Resolved, categoryID int64, matched *AlbumPlacement) (string, error)
}

// ImporterConfig is what an Importer needs; Tool is required. Without a Committer units are identified and placed
// nowhere; Search, Albums, AcoustID and Provenance each add a rung of identification when set.
type ImporterConfig struct {
	// Threshold and Categories are the configured commit line and the libraries' clear-lead switch; nil keeps the defaults.
	Threshold  func() float64
	Categories works.CategoryReader
	Tool       mediatool.Tool
	Search     Searcher
	Albums     AlbumLookup
	AcoustID   AcoustIDLookup
	// Videos names the videos of a download from MusicBrainz; nil leaves them unverified.
	Videos VideoLookup
	// WantedVideo answers the video work the files were brought in for, nil when it is none.
	WantedVideo func(ctx context.Context, wanted batch.Wanted) (*VideoIdentity, error)
	// Kinds answers a library's kind (Concert videos, Music videos); nil for none.
	Kinds     func(categoryID int64) string
	Committer UnitCommitter
	// Provenance answers the release groups the files were brought in for, which album identification always scores.
	Provenance func(ctx context.Context, wanted batch.Wanted) ([]string, error)
	// Profile holds a download that named no format to what the probe finds; nil trusts every release.
	Profile *ProfileGate
	// Audio holds arriving files to their samples before anything is placed; nil checks nothing.
	Audio *AudioGate
	// FS reads the sheets beside a download's files; nil reads none.
	FS fsx.FS
	// Spoken is the spoken-word check of an identified album; nil trusts every identification.
	Spoken SpokenSource
	Logger *slog.Logger
	// Identity tells a tracked album from a new one when unknown items are held; nil holds nothing.
	Identity works.Knower
}

// ProfileGate is the check at import of a release that claimed no format: the probe decides against the library's profiles.
type ProfileGate struct {
	// Claimless says the release an acquisition was grabbed as names no format, so nothing but the probe tells what it is.
	Claimless func(ctx context.Context, acquisitionID int64) bool
	// Accepts says a probed file passes one of the library's quality profiles; known is false when it has none to judge by.
	Accepts func(categoryID int64, facts score.Facts) (accepts, known bool)
}

// Importer is Lidarr's import behind the import job's batch contract: identify each unit from its tags, its album
// and its audio, decide, and place what clears the session's threshold.
type Importer struct {
	config ImporterConfig
	// matcher is music's IDENTIFY over the import's lookups, the one a library scan asks too.
	matcher Matcher
	logger  *slog.Logger
	// inspected holds the probes the inspection read, until the batch that follows takes them.
	inspected *probeMemo
}

var (
	_ batch.Importer      = Importer{}
	_ batch.HeldCommitter = Importer{}
	_ batch.TagEvidence   = Importer{}
	_ batch.ReleaseReader = Importer{}
)

// NewImporter builds one.
func NewImporter(config ImporterConfig) Importer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	matcher := NewMatcher(MatcherConfig{
		Search: config.Search, Albums: config.Albums, Fingerprints: config.Tool, AcoustID: config.AcoustID, Logger: logger,
		Threshold: config.Threshold, Categories: config.Categories,
	})
	return Importer{config: config, matcher: matcher, logger: logger, inspected: &probeMemo{}}
}

// ReleaseFactsOf reads a release name for the facts an import keeps with the files it brought; false when it names no
// format and no source, as an ordinary album folder does.
func (Importer) ReleaseFactsOf(title string) (batch.ReleaseFacts, bool) {
	attributes := parse.Parse(title).Attributes
	if attributes.Source == "" && !NamesAFormat(title) {
		return batch.ReleaseFacts{}, false
	}
	revision := 1
	if attributes.ProperRepack {
		revision = 2
	}
	return batch.ReleaseFacts{Source: attributes.Source, Group: attributes.ReleaseGroup, Revision: revision}, true
}

// InspectTags implements batch.TagEvidence: the tags of the audio files among relPaths, read in one batch.
func (i Importer) InspectTags(ctx context.Context, root string, relPaths []string) (inspect.TagGrouper, error) {
	audio := make([]string, 0, len(relPaths))
	for _, relPath := range relPaths {
		if filekind.Of(relPath) == filekind.Audio {
			audio = append(audio, relPath)
		}
	}
	if len(audio) == 0 {
		return nil, nil
	}
	unreadable := 0
	remember := func(absolute string, probe mediatool.Probe) {
		if probe.Err != nil {
			unreadable++
		}
		i.inspected.put(absolute, probe)
	}
	grouper, err := buildInspectTagGrouper(ctx, i.config.Tool, root, audio, remember)
	if unreadable > 0 {
		i.logger.Warn("music: files whose tags could not be read stay untagged for grouping", "root", root, "files", unreadable)
	}
	if err != nil || i.config.Albums == nil || !splitAudioFolder(grouper, relPaths) {
		return grouper, err
	}
	return i.keepNamedFolderWhole(ctx, root, relPaths, grouper), nil
}

// keepNamedFolderWhole is the grouper for a folder its tags split, kept one unit when its own name names a release
// MusicBrainz holds with about its track count (a compilation of singles); a folder of loose singles stays split.
func (i Importer) keepNamedFolderWhole(ctx context.Context, root string, relPaths []string, grouper inspect.TagGrouper) inspect.TagGrouper {
	folder := path.Base(path.Join(root, commonDirectory(relPaths)))
	releaseGroup, err := FolderRelease(ctx, i.config.Albums, folder, albumFiles(relPaths))
	if err != nil {
		i.logger.Warn("music: folder name could not be checked, its tags group it", "folder", folder, "error", err)
	}
	if releaseGroup == "" {
		return grouper
	}
	return wholeFolderGrouper(grouper, relPaths, releaseGroup)
}

// probesFor reads the tags of the files, asking the tool only for those the inspection did not already read.
func (i Importer) probesFor(ctx context.Context, absolute []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(absolute))
	var missing []string
	var missingAt []int
	for index, one := range absolute {
		if probe, found := i.inspected.take(one); found {
			probes[index] = probe
			continue
		}
		missing = append(missing, one)
		missingAt = append(missingAt, index)
	}
	if len(missing) == 0 {
		return probes, nil
	}
	read, err := i.config.Tool.ReadTags(ctx, missing)
	if err != nil {
		return nil, err
	}
	for k, at := range missingAt {
		if k < len(read) {
			probes[at] = read[k]
		}
	}
	return probes, nil
}

// unreadTags is the tag source of the name stage: it has read nothing, so the search identifier falls back to the folder.
type unreadTags struct{}

func (unreadTags) TagsFor(context.Context, model.FileRef) (mediatool.Tags, error) { return nil, nil }

// MatchUnits implements batch.Matcher: each unit's album by its tags, its tracklist and its audio, the files read
// here; NamesOnly and InPlace are the Matcher's own.
func (i Importer) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	if request.NamesOnly || request.InPlace {
		return i.matcher.MatchUnits(ctx, request)
	}
	identified, err := i.identify(ctx, batch.Request{
		CategoryID: request.CategoryID, SourcePath: request.SourcePath, AcquisitionID: request.AcquisitionID,
		Units: request.Units, UnitIDs: make([]int64, len(request.Units)), Threshold: request.Threshold,
	})
	matches := make([]batch.UnitMatch, len(request.Units))
	if err != nil {
		i.logger.Warn("music: units not identified", slog.Any("error", err))
		return matches
	}
	for index, result := range identified.results {
		matches[index] = unitMatchOf(identified.decisions[index], result)
	}
	return matches
}

// nameMatchTitle is "Artist - Album" as the search read it.
func nameMatchTitle(best model.Identification) string {
	var artist, title string
	for _, evidence := range best.Evidence {
		switch evidence.Kind {
		case EvidenceArtist:
			artist = evidence.Detail
		case EvidenceTitle:
			title = evidence.Detail
		}
	}
	return combinedTitle(artist, title)
}

// identifyParallelism bounds IDENTIFY's fan-out across one batch's units; writes stay with the import job.
const identifyParallelism = 8

// identifiedBatch is IDENTIFY's outcome for an import's units, parallel to them, with what DECIDE and PLACE read again.
type identifiedBatch struct {
	relPaths        []string
	probes          []mediatool.Probe
	tags            Resolved
	decisions       []library.UnitDecision
	results         []model.ChainResult
	matched         []*AlbumPlacement
	videoIdentities [][]*VideoIdentity
}

// identify runs the chain and the album refiner over every unit, a video unit by its own lookup; one bad unit fails alone.
func (i Importer) identify(ctx context.Context, request batch.Request) (identifiedBatch, error) {
	// The import is looked up in its library's provider order; one deciding per unit has none yet and takes the default.
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	var relPaths []string
	for _, unit := range request.Units {
		for _, f := range unit.Media {
			relPaths = append(relPaths, f.RelPath)
		}
	}
	absolute := make([]string, len(relPaths))
	for index, rel := range relPaths {
		absolute[index] = path.Join(request.SourcePath, rel)
	}
	probes, err := i.probesFor(ctx, absolute)
	if err != nil {
		return identifiedBatch{}, fmt.Errorf("music: probe batch: %w", err)
	}
	i.withSheets(request, probes)
	tags := UnitTagSourceFor(request.SourcePath, probes)
	// A second opinion raises request.Threshold; the chain must not stop early on a candidate it would then refuse.
	cfg := model.ChainConfig{
		AcceptThreshold: max(DefaultAcceptThreshold, request.Threshold), AmbiguityThreshold: request.Threshold,
		Lead: works.LeadRule(i.matcher.categories, request.CategoryID, i.matcher.threshold, batch.MatchRequest{Threshold: request.Threshold}),
	}
	refine := i.matcher.albumRefiner(request.SourcePath, relPaths, probes, request.Threshold, i.provenanceSeeds(ctx, request.Wanted()))
	// A grabbed download is what it was grabbed for; a correction only speaks for what a person pointed at.
	if request.AcquisitionID == nil {
		refine = i.matcher.recalled(request.CategoryID, request.SourcePath, refine)
	}

	decisions := make([]library.UnitDecision, len(request.Units))
	results := make([]model.ChainResult, len(request.Units))
	matched := make([]*AlbumPlacement, len(request.Units))
	videoIdentities := make([][]*VideoIdentity, len(request.Units))
	identifiers := i.matcher.identifiers(request.SourcePath, tags)
	identified := parallel.Do(ctx, len(request.Units), identifyParallelism, func(ctx context.Context, index int) error {
		ctx = batch.Listening(ctx, request.Units[index])
		if isVideoUnit(request.Units[index]) {
			decisions[index] = i.decideVideoUnit(ctx, request, index, relPaths, probes, videoIdentities, cfg.AmbiguityThreshold)
			return nil
		}
		decisions[index], results[index], matched[index] = identifyUnit(ctx, request.UnitIDs[index], request.Units[index], identifiers, cfg, refine)
		return nil
	})
	for index, err := range identified {
		if err != nil {
			// One bad unit does not fail the batch, a panicking one included.
			decisions[index] = library.UnitDecision{UnitID: request.UnitIDs[index], Decision: string(model.DecisionFailed)}
		}
	}
	return identifiedBatch{
		relPaths: relPaths, probes: probes, tags: tags, decisions: decisions, results: results, matched: matched, videoIdentities: videoIdentities,
	}, nil
}

// ImportBatch implements batch.Importer through the one import pipeline (plan/09 section 11).
func (i Importer) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	pipeline := works.Pipeline[albumPlan]{Type: albumUnits{i}, MediaType: "music", Logger: i.logger}
	pipeline.Known = i.config.Identity
	return pipeline.ImportBatch(ctx, request)
}

// albumPlan is what PLACE reads of a unit: the batch IDENTIFY read it in, its place there, and whether the profile gate applies.
type albumPlan struct {
	read      *identifiedBatch
	index     int
	claimless bool
}

// albumUnits is music's part of the import pipeline: IDENTIFY by tags, tracklist and audio, PLACE by the Committer.
type albumUnits struct {
	importer Importer
}

var (
	_ works.UnitType[albumPlan] = albumUnits{}
	_ works.Factual[albumPlan]  = albumUnits{}
)

// UnitFacts implements works.Factual: the album and artist the unit was matched to, and the release group's genres
// (the artist's when it has none), else what its tags say.
func (u albumUnits) UnitFacts(ctx context.Context, _ batch.Request, unit inspect.Unit, identified works.Identified[albumPlan]) batch.Facts {
	plan := identified.Plan
	facts := batch.Facts{External: identified.External}
	if isVideoUnit(unit) {
		return facts
	}
	if matched := plan.read.matched[plan.index]; matched != nil {
		facts.Title, facts.Artist = matched.AlbumTitle, matched.ArtistName
	}
	if len(unit.Media) > 0 {
		if tags, err := plan.read.tags.TagsFor(ctx, model.FileRef{RelPath: unit.Media[0].RelPath}); err == nil {
			facts.Title = cmp.Or(facts.Title, tags.First("album"))
			facts.Artist = cmp.Or(facts.Artist, tags.First("albumartist", "album_artist", "artist"))
			if genre := tags.First("genre"); genre != "" {
				facts.Genres = []string{genre}
			}
		}
	}
	best := plan.read.results[plan.index].Best
	if u.importer.config.Spoken == nil || best == nil || best.ExternalID == nil || best.ExternalID.Provider != ProviderReleaseGroup {
		return facts
	}
	signals, err := u.importer.config.Spoken.ReleaseGroupSignals(ctx, best.ExternalID.ExternalID)
	if err != nil {
		return facts
	}
	if genres := signals.Genres; len(genres) > 0 {
		facts.Genres = genres
	} else if len(signals.ArtistGenres) > 0 {
		facts.Genres = signals.ArtistGenres
	}
	return facts
}

// IdentifyBatch implements works.UnitType; a spoken recording is held below the threshold so another type is asked for it.
func (u albumUnits) IdentifyBatch(ctx context.Context, request batch.Request) (works.IdentifiedBatch[albumPlan], error) {
	i := u.importer
	read, err := i.identify(ctx, request)
	if err != nil {
		return works.IdentifiedBatch[albumPlan]{}, err
	}
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	lengths := meanTrackLengths(request.Units, read.probes)
	claimless := !request.Preview && request.CategoryID != 0 && i.config.Committer != nil && i.claimless(ctx, request)
	units := make([]works.Identified[albumPlan], len(request.Units))
	for index, decision := range read.decisions {
		best := read.results[index].Best
		sure := decision.Decision == library.UnitCommit || (decision.Decision == library.UnitQueue && decision.Confidence >= request.Threshold)
		if sure && i.spokenWord(ctx, best, lengths[index]) {
			decision.Decision, decision.Reason, decision.Confidence = library.UnitQueue, ReasonSpokenWord, spokenHeldConfidence
		}
		units[index] = works.Identified[albumPlan]{Decision: decision, Plan: albumPlan{read: &read, index: index, claimless: claimless}}
		if best != nil {
			units[index].External = best.ExternalID
		}
	}
	return works.IdentifiedBatch[albumPlan]{Units: units}, nil
}

// PlaceUnit implements works.UnitType: a video unit as unverified video works, an album by the Committer; without a
// Committer nothing is placed.
func (u albumUnits) PlaceUnit(ctx context.Context, request batch.Request, unit inspect.Unit, identified works.Identified[albumPlan]) (*library.Placement, error) {
	i, plan := u.importer, identified.Plan
	if i.config.Committer == nil {
		return nil, nil
	}
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	unitID := request.UnitIDs[plan.index]
	if isVideoUnit(unit) {
		placed, err := i.commitVideoUnit(ctx, request, plan.index, plan.read.relPaths, plan.read.probes, plan.read.videoIdentities[plan.index])
		if err != nil {
			return nil, err
		}
		return i.placement(unitID, placed), nil
	}
	best := plan.read.results[plan.index].Best
	if best == nil {
		return nil, nil
	}
	tags := plan.read.tags
	if i.config.Audio != nil {
		// A person's own commit of a held unit does not pass here: the gates act on the automatic import only.
		rejections, lossy := i.config.Audio.inspect(ctx, request.CategoryID, unit, tags, i.logger)
		if len(rejections) > 0 {
			return nil, &batch.RejectedError{MediaType: string(MediaType), Rejections: rejections}
		}
		tags.LossyOrigin = lossy
	}
	if plan.claimless && !i.probedFilesFit(request, unit, plan.read.relPaths, plan.read.probes, tags.LossyOrigin) {
		return nil, &batch.SkipError{Reason: library.UnitReasonBelowProfile}
	}
	placed, err := i.config.Committer.CommitMatchedUnit(ctx, request.SourcePath, unit, *best, tags, request.CategoryID, plan.read.matched[plan.index], request.Ladder,
		cmp.Or(request.ReleaseTitle, request.FolderName()), request.Unknown.Monitor)
	if err != nil {
		return nil, err
	}
	return i.placement(unitID, placed), nil
}

// ReasonSpokenWord holds a unit that identified as an audio drama or audiobook: it belongs in an audiobook library, not a music one.
const ReasonSpokenWord = "spoken word, not music: it belongs in an audiobook library"

// spokenHeldConfidence is what a unit held as spoken word keeps: below any threshold, so another type is asked.
const spokenHeldConfidence = 0.5

// spokenWord says the unit is spoken word: its files run chapter-long, or the identified album reads as such; an album
// whose signals cannot be read is trusted.
func (i Importer) spokenWord(ctx context.Context, best *model.Identification, meanLength time.Duration) bool {
	signals := spokenword.Signals{MeanTrackLength: meanLength}
	if i.config.Spoken != nil && best != nil && best.ExternalID != nil && best.ExternalID.Provider == ProviderReleaseGroup {
		if read, err := i.config.Spoken.ReleaseGroupSignals(ctx, best.ExternalID.ExternalID); err == nil {
			read.MeanTrackLength = meanLength
			signals = read
		}
	}
	return spokenword.Classify(signals).Spoken
}

// meanTrackLengths is each unit's mean file length over the probes read for the batch's files in unit order, 0 for a unit none were measured for.
func meanTrackLengths(units []inspect.Unit, probes []mediatool.Probe) []time.Duration {
	lengths := make([]time.Duration, len(units))
	at := 0
	for index, unit := range units {
		var total time.Duration
		measured := 0
		for range unit.Media {
			if at < len(probes) && probes[at].Err == nil && probes[at].Measured.Duration > 0 {
				total += probes[at].Measured.Duration
				measured++
			}
			at++
		}
		if measured > 0 {
			lengths[index] = total / time.Duration(measured)
		}
	}
	return lengths
}

// ReasonVideoUnit is why a unit of video files is not identified as an album: it is recorded as video works until a lookup names them.
const ReasonVideoUnit = "video files are recorded unverified, not matched as an album"

// isVideoUnit says every file of the unit is a video (a music library's concert film or clip).
func isVideoUnit(unit inspect.Unit) bool {
	return len(unit.Media) > 0 && !slices.ContainsFunc(unit.Media, func(file inspect.File) bool { return !IsVideoFile(file.RelPath) })
}

// decideVideoUnit names each video of a unit by MusicBrainz; the unit commits when every one is named at the threshold,
// else it waits unmatched and is added unverified. videoIdentities[index] receives what was found.
func (i Importer) decideVideoUnit(
	ctx context.Context, request batch.Request, index int, relPaths []string, probes []mediatool.Probe, videoIdentities [][]*VideoIdentity, threshold float64,
) library.UnitDecision {
	unit := request.Units[index]
	kind := ""
	if i.config.Kinds != nil {
		kind = i.config.Kinds(request.CategoryID)
	}
	byPath := make(map[string]mediatool.Probe, len(probes))
	for at, probe := range probes {
		byPath[relPaths[at]] = probe
	}
	identities := make([]*VideoIdentity, len(unit.Media))
	named := 0
	var confidence float64
	// A download grabbed for one wanted video is that video, whatever its name says; with several files it cannot tell which.
	var grabbedFor *VideoIdentity
	if i.config.WantedVideo != nil && request.Wanted().Known() && len(unit.Media) == 1 {
		var err error
		if grabbedFor, err = i.config.WantedVideo(ctx, request.Wanted()); err != nil {
			i.logger.Warn("music: wanted video of an import not read", slog.Any("error", err))
		}
	}
	for at, file := range unit.Media {
		claim := InspectVideo(file.RelPath, byPath[file.RelPath], kind)
		identity, err := grabbedFor, error(nil)
		if identity == nil {
			identity, err = IdentifyVideo(ctx, i.config.Videos, claim, threshold)
		}
		if err != nil {
			i.logger.Warn("music: video lookup failed", slog.String("path", file.RelPath), slog.Any("error", err))
		}
		identities[at] = identity
		if identity != nil {
			named++
			confidence = identity.Confidence
		}
	}
	videoIdentities[index] = identities
	if named == len(unit.Media) && !request.Preview {
		return library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitCommit, Confidence: confidence}
	}
	return library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitQueue, Reason: ReasonVideoUnit, Confidence: confidence}
}

// commitVideoUnit adds a video unit as unverified video works; the committer must be a VideoCommitter.
func (i Importer) commitVideoUnit(
	ctx context.Context, request batch.Request, index int, relPaths []string, probes []mediatool.Probe, identities []*VideoIdentity,
) (Placed, error) {
	committer, ok := i.config.Committer.(VideoCommitter)
	if !ok {
		return Placed{}, errors.New("music: the committer places no video")
	}
	unit := request.Units[index]
	byPath := make(map[string]mediatool.Probe, len(probes))
	for at, probe := range probes {
		byPath[relPaths[at]] = probe
	}
	unitProbes := make([]mediatool.Probe, len(unit.Media))
	for at, file := range unit.Media {
		unitProbes[at] = byPath[file.RelPath]
	}
	return committer.CommitVideoUnit(ctx, request.SourcePath, unit, unitProbes, identities, request.CategoryID, request.Ladder, cmp.Or(request.ReleaseTitle, request.FolderName()))
}

// CommitHeld implements batch.HeldCommitter: the album a person named, or the unit's own top candidate. A unit
// already added as an unverified album has its files moved onto the album instead of placed a second time.
func (i Importer) CommitHeld(ctx context.Context, request batch.HeldRequest) (library.Placement, error) {
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	best, ok := chosenIdentification(request)
	if !ok {
		return library.Placement{}, batch.ErrUnresolved
	}
	if i.config.Committer == nil {
		return library.Placement{}, fmt.Errorf("music: commit held unit: no committer")
	}
	if unverified, ok := i.config.Committer.(UnverifiedCommitter); ok && request.WorkID != 0 && len(request.Pairs) == 0 {
		placed, err := unverified.IdentifyUnverified(ctx, request.WorkID, best, request.CategoryID)
		if err != nil {
			return library.Placement{}, err
		}
		// The unit's files were recorded when it was added; only the album they belong to changes.
		return library.Placement{
			WorkID: placed.WorkID, WorkCreated: placed.WorkCreated, EditionID: placed.EditionID, EditionCreated: placed.EditionCreated,
		}, nil
	}
	var matched *AlbumPlacement
	if len(request.Pairs) > 0 {
		var err error
		if matched, request, err = i.pairedPlacement(ctx, request); err != nil {
			return library.Placement{}, err
		}
	}
	probes, err := i.readProbes(ctx, request)
	if err != nil {
		return library.Placement{}, err
	}
	if matched == nil {
		matched = i.namedAlbumPlacement(ctx, request, probes)
	}
	var ladder []string
	if request.CopyOnly {
		ladder = placer.CopyOnly()
	}
	placed, err := i.config.Committer.CommitMatchedUnit(ctx, request.SourcePath, request.Unit, best,
		UnitTagSourceFor(request.SourcePath, probes), request.CategoryID, matched, ladder, cmp.Or(request.ReleaseTitle, request.FolderName()), request.Monitor)
	if err != nil {
		return library.Placement{}, err
	}
	return *i.placement(0, placed), nil
}

// chosenIdentification is what a held unit is placed as: the album a person named outranks any guess.
func chosenIdentification(request batch.HeldRequest) (model.Identification, bool) {
	if request.As != nil && request.Guess == 0 {
		return model.Identification{
			Strategy:   "manual",
			ExternalID: &model.ExternalID{Provider: request.As.Provider, ExternalID: request.As.ExternalID, Confidence: 1},
			Precedence: model.PrecedenceAsserted,
			Confidence: 1,
		}, true
	}
	if request.Top == nil {
		return model.Identification{}, false
	}
	return *request.Top, true
}

// placement is placed in the form the import session records, with its naming notices logged.
func (i Importer) placement(unitID int64, placed Placed) *library.Placement {
	for mediaObjectID, messages := range placed.PathWarnings {
		for _, message := range messages {
			i.logger.Warn("import commit: naming warning",
				slog.Int64("unit_id", unitID), slog.Int64("media_object_id", mediaObjectID), slog.String("warning", message))
		}
	}
	for _, skipped := range placed.ExtrasSkipped {
		i.logger.Warn("import commit: extra file not placed", slog.Int64("unit_id", unitID), slog.String("reason", skipped))
	}
	extras := make([]library.UnitExtra, len(placed.Extras))
	for index, relPath := range placed.Extras {
		extras[index] = library.UnitExtra{RootFolderID: placed.RootFolderID, RelPath: relPath}
	}
	return &library.Placement{
		WorkID: placed.WorkID, WorkCreated: placed.WorkCreated, EditionID: placed.EditionID, EditionCreated: placed.EditionCreated,
		MediaObjectIDs: placed.MediaObjectIDs, LibraryPathIDs: placed.LibraryPathIDs, SourceRels: placed.SourceRels,
		TransferMethods: placed.TransferMethodNames(), Extras: extras,
	}
}

// provenanceSeeds are the release groups the files were brought in for, none for any other import; best-effort.
func (i Importer) provenanceSeeds(ctx context.Context, wanted batch.Wanted) []string {
	if i.config.Provenance == nil || !wanted.Known() {
		return nil
	}
	seeds, err := i.config.Provenance(ctx, wanted)
	if err != nil {
		i.logger.Warn("import provenance unreadable", slog.Any("error", err))
	}
	return seeds
}

// identifyUnit runs IDENTIFY for one unit and turns DECIDE's outcome into a decision; an unreadable unit is FAILED.
func identifyUnit(
	ctx context.Context, unitID int64, unit inspect.Unit, identifiers []model.Identifier, cfg model.ChainConfig, refine refineUnit,
) (library.UnitDecision, model.ChainResult, *AlbumPlacement) {
	result, err := IdentifyUnit(ctx, unit, identifiers, cfg)
	var placement *AlbumPlacement
	if err == nil && refine != nil {
		result, placement = refine(ctx, unit, result)
	}
	decision := model.DecisionFailed
	var confidence float64
	var candidatesJSON string
	if err == nil {
		decision = model.Decide(result)
		confidence = batch.BestConfidence(result.Candidates)
		if result.Best != nil {
			confidence = result.Best.Confidence
		}
		if len(result.Candidates) > 0 {
			if data, marshalErr := json.Marshal(result.Candidates); marshalErr == nil {
				candidatesJSON = string(data)
			}
		}
	}
	return library.UnitDecision{UnitID: unitID, Decision: string(decision), Confidence: confidence, CandidatesJSON: candidatesJSON},
		result, placement
}

// namedAlbumPlacement places a unit a person named as an album under that album, not under what its files and folder
// say: tracks matched to its tracklist when they fit, else just its title and artist. Nil when nothing is named.
func (i Importer) namedAlbumPlacement(ctx context.Context, request batch.HeldRequest, probes []mediatool.Probe) *AlbumPlacement {
	if i.config.Albums == nil || request.As == nil || request.Guess != 0 || request.As.Provider != ProviderReleaseGroup {
		return nil
	}
	var locals []LocalTrack
	var relPaths []string
	for index, media := range request.Unit.Media {
		if index < len(probes) && probes[index].Err == nil {
			locals = append(locals, ReadLocalTrack(probes[index].Tags, probes[index].Measured, media.RelPath))
			relPaths = append(relPaths, media.RelPath)
		}
	}
	decision, err := IdentifyAlbum(ctx, i.config.Albums, musicbrainz.PriorityIdentify, locals, Seeds{Grabbed: []string{request.As.ExternalID}})
	if err == nil && decision.Best != nil && decision.Best.Candidate.ReleaseGroup.MBID == request.As.ExternalID {
		return PlacementOf(decision, relPaths)
	}
	group, _, err := i.config.Albums.Album(ctx, musicbrainz.PriorityIdentify, request.As.ExternalID, "")
	if err != nil {
		i.logger.Warn("named album could not be looked up", slog.String("album", request.As.ExternalID), slog.Any("error", err))
		return nil
	}
	return &AlbumPlacement{AlbumTitle: group.Title, ArtistName: creditNames(group.ArtistCredit)}
}

// claimless says the import is of a download whose release named no format and a profile gate is set.
func (i Importer) claimless(ctx context.Context, request batch.Request) bool {
	gate := i.config.Profile
	return gate != nil && gate.Claimless != nil && gate.Accepts != nil && request.AcquisitionID != nil && request.CategoryID != 0 &&
		gate.Claimless(ctx, *request.AcquisitionID)
}

// probedFilesFit is whether every audio file of the unit, as probed, passes a profile of the library; a file nothing can
// judge passes, and a file that could not be probed is left to the placing.
func (i Importer) probedFilesFit(
	request batch.Request, unit inspect.Unit, relPaths []string, probes []mediatool.Probe, lossyOrigin map[string][]model.BandLevel,
) bool {
	at := make(map[string]int, len(relPaths))
	for index, rel := range relPaths {
		at[rel] = index
	}
	for _, file := range unit.Media {
		index, found := at[file.RelPath]
		if !found || index >= len(probes) || probes[index].Err != nil || probes[index].Measured.AudioCodec == "" {
			continue
		}
		measured := probes[index].Measured
		facts := arrivedFacts(measured, file.RelPath, request.ReleaseTitle, lossyOrigin[file.RelPath])
		if accepts, known := i.config.Profile.Accepts(request.CategoryID, facts); known && !accepts {
			i.logger.Info("import: a probed file meets no profile of the library", slog.String("file", file.RelPath), slog.String("codec", measured.AudioCodec))
			return false
		}
	}
	return true
}
