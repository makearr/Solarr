package tv

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/importing/rules"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

type (
	// PlacementRoots is the settings-side facts placing a file needs.
	PlacementRoots = placer.Roots
	// PlacementAffinity keeps a series on one root once placed.
	PlacementAffinity = placer.Affinity
	// BlockedContent is the ADR-53 hash gate.
	BlockedContent = placer.Blocked
)

// AcquisitionSource finds the desired item a finished download was grabbed for.
type AcquisitionSource = batch.AcquisitionSource

// ImporterConfig is what an Importer needs; Logger, TransferLadder, RenameOnImport and GroupID are optional.
type ImporterConfig struct {
	FS           fsx.FS
	Roots        PlacementRoots
	Affinity     PlacementAffinity
	Physical     library.Physical
	Series       library.Series
	Reader       library.SeriesReader
	Identity     library.Identity
	Desired      library.Desired
	Acquisitions AcquisitionSource
	Resolver     Resolver
	// Recall is how a person's placings number a release group.
	Recall     batch.Recall
	Categories interface {
		Category(id int64) (settings.Category, bool)
	}
	BlockedContent BlockedContent
	// Exclusions lifts a series' exclusion when a person names it for a held unit; nil lifts nothing.
	Exclusions interface {
		Allow(ctx context.Context, mediaType, provider, externalID string) error
	}
	Clock          clock.Clock
	Logger         *slog.Logger
	TransferLadder func() []mover.PlaceMethod
	// ExtraFiles lists the extensions of files brought along into a library with the episode they are named after; nil
	// brings none.
	ExtraFiles func(categoryID int64) []string
	// SubtitlePolicy is what the quality settings keep of subtitles; nil keeps the defaults.
	SubtitlePolicy placer.SubtitlePolicy
	RenameOnImport func() bool
	GroupID        func(name string) (int, error)
	// BelowCutoff says an owned file misses its library's cutoff, so a download may replace it; nil lets any owned
	// file of an upgrading season be replaced.
	BelowCutoff func(categoryID int64, file library.EpisodeFile) bool
	// RefuseWorse judges a file about to replace an owned one before anything is placed: the rejection says it does not
	// strictly win; nil places it. nil skips the judgement (the cutoff check settles afterwards).
	RefuseWorse func(ctx context.Context, categoryID, itemID int64, arrived mediatool.Measured, arrivedName, releaseTitle string, owned library.EpisodeFile) (*model.Rejection, error)
	// Probe measures a downloaded video file for the sample and audio checks; ok is false when it cannot be read. nil
	// skips those two checks.
	Probe func(ctx context.Context, absolutePath string) (measured mediatool.Measured, ok bool)
	// Fingerprint takes a downloaded video's phash and reads its length for the duplicate check; ok is false when it
	// cannot. nil skips the check.
	Fingerprint func(ctx context.Context, absolutePath string) (phash uint64, durationMs int64, ok bool)
	// SameVideos are the files of a series that show the same pictures as a phash.
	SameVideos func(ctx context.Context, workID int64, phash uint64, durationMs int64) ([]int64, error)
	// SeriesVideos loads a series' hashed files once and answers which of them show the same pictures as a hash; with it
	// a unit of many files reads the series once. nil asks SameVideos per file.
	SeriesVideos func(ctx context.Context, workID int64) (same func(phash uint64, durationMs int64) []int64, err error)
	// ParallelFiles is how many of a unit's files are fingerprinted at once; nil or below 2 reads one at a time.
	ParallelFiles func() int
	// DuplicateCheck says whether the check is on; nil leaves it on.
	DuplicateCheck func() bool
	// AfterPlacing is told of each series an import placed episodes of; nil is told nothing.
	AfterPlacing func(ctx context.Context, categoryID, workID int64)
	// SharedFiles asks for the shared-broadcast pass after an imported episode turned out linked; nil never asks.
	SharedFiles func(ctx context.Context) error
}

// Importer is the TV module's batch importer: it works out which episodes a folder of video files holds, names and
// places each file below the series folder, and records which episodes it covers. What it cannot place waits for a
// person in the Review queue.
type Importer struct {
	config ImporterConfig
	logger *slog.Logger
	placer placer.Placer
	// matcher is the TV type's IDENTIFY over the importer's resolver, the one its library scan asks in place.
	matcher Matcher
}

// NewImporter builds the importer.
func NewImporter(config ImporterConfig) Importer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	matcher := Matcher{Resolver: config.Resolver, FS: config.FS, Clock: config.Clock, Reader: config.Reader}
	return Importer{config: config, logger: logger, matcher: matcher, placer: placer.New(placer.Config{
		FS: config.FS, Roots: config.Roots, Affinity: config.Affinity, Identity: config.Identity, Blocked: config.BlockedContent,
		Clock: config.Clock, Logger: logger, TransferLadder: config.TransferLadder, GroupID: config.GroupID,
		SubtitlePolicy: config.SubtitlePolicy,
	})}
}

var _ batch.Importer = Importer{}

// MatchUnits implements batch.Matcher: the type's own, the one its library scan asks in place.
func (i Importer) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return i.matcher.MatchUnits(ctx, request)
}

// ImportBatch implements batch.Importer through the one import pipeline (plan/09 section 11).
func (i Importer) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	return works.Pipeline[seriesPlan]{Type: seriesUnits{i}, MediaType: "tv", Logger: i.logger, AfterPlacing: i.afterPlacing, Releaser: i.config.Identity, Known: i.config.Identity}.ImportBatch(ctx, request)
}

// seriesPlan is what PLACE reads of a unit: whether it may upgrade, and the release the download was grabbed as.
type seriesPlan struct {
	upgrade       bool
	releaseTitle  string
	expectedParts []string
}

// seriesUnits is TV's part of the import pipeline: a download's series, else each unit's match, placed episode by episode.
type seriesUnits struct {
	importer Importer
}

var (
	_ works.UnitType[seriesPlan] = seriesUnits{}
	_ works.Ensurer              = seriesUnits{}
)

// IdentifyBatch implements works.UnitType.
func (u seriesUnits) IdentifyBatch(ctx context.Context, request batch.Request) (works.IdentifiedBatch[seriesPlan], error) {
	i := u.importer
	var seeded int64
	var upgrade bool
	if request.AcquisitionID != nil {
		var err error
		if seeded, upgrade, err = i.seedSeries(ctx, *request.AcquisitionID); err != nil {
			return works.IdentifiedBatch[seriesPlan]{}, fmt.Errorf("tv import: read the download's target: %w", err)
		}
		if request.ReleaseTitle, request.ExpectedParts, err = i.grabbed(ctx, *request.AcquisitionID); err != nil {
			return works.IdentifiedBatch[seriesPlan]{}, fmt.Errorf("tv import: read the download's release: %w", err)
		}
	} else if request.ItemID != nil {
		item, err := i.config.Desired.Get(ctx, *request.ItemID)
		if err != nil {
			return works.IdentifiedBatch[seriesPlan]{}, fmt.Errorf("tv import: read the wanted item: %w", err)
		}
		seeded = item.WorkID
	}
	var matches []batch.UnitMatch
	if seeded == 0 {
		matches = i.MatchUnits(ctx, batch.MatchRequestOf(request, false))
	}
	units := make([]works.Identified[seriesPlan], len(request.Units))
	for index := range request.Units {
		decision := library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitQueue, Reason: "no episode of a known series was found in it"}
		workID, candidates := seeded, []model.Identification(nil)
		var external *model.ExternalID
		if seeded == 0 && index < len(matches) {
			workID, external, candidates = matches[index].WorkID, matches[index].External, matches[index].Candidates
		}
		if workID <= 0 && external != nil {
			decision.Decision, decision.Reason, decision.Confidence = library.UnitCommit, "", 1
			works.RecordLead(&decision, matches[index])
			units[index] = works.Identified[seriesPlan]{Decision: decision, External: external, Plan: seriesPlan{
				releaseTitle: request.ReleaseTitle, expectedParts: request.ExpectedParts,
			}}
			continue
		}
		if workID <= 0 {
			decision.Confidence, decision.CandidatesJSON = batch.BestConfidence(candidates), library.CandidatesJSON(candidates)
			decision.Reason = batch.HeldReason(candidates, decision.Reason)
			units[index] = works.Identified[seriesPlan]{Decision: decision}
			continue
		}
		decision.Decision, decision.Reason, decision.Confidence, decision.WorkID = library.UnitCommit, "", 1, &workID
		if seeded == 0 && index < len(matches) {
			works.RecordLead(&decision, matches[index])
		}
		units[index] = works.Identified[seriesPlan]{Decision: decision, WorkID: workID, Asserted: seeded != 0, Plan: seriesPlan{
			upgrade: upgrade && workID == seeded, releaseTitle: request.ReleaseTitle, expectedParts: request.ExpectedParts,
		}}
	}
	return works.IdentifiedBatch[seriesPlan]{Units: units}, nil
}

// EnsureUnit implements works.Ensurer: the series the unit resolved to is added, with its episodes, before its files are placed.
func (u seriesUnits) EnsureUnit(ctx context.Context, request batch.Request, _ inspect.Unit, external model.ExternalID) (int64, bool, error) {
	return u.importer.config.Resolver.EnsureWork(ctx, request.CategoryID, external, request.Unknown.Monitor)
}

// PlaceUnit implements works.UnitType, saying TV's own refusals in the pipeline's words.
func (u seriesUnits) PlaceUnit(ctx context.Context, request batch.Request, unit inspect.Unit, identified works.Identified[seriesPlan]) (*library.Placement, error) {
	request.ReleaseTitle, request.ExpectedParts = identified.Plan.releaseTitle, identified.Plan.expectedParts
	unit, refused := u.importer.config.Recall.Unrefused(ctx, request.CategoryID, unit, identified.WorkID)
	if len(unit.Media) == 0 {
		return nil, &batch.RejectedError{MediaType: MediaType, Rejections: refused}
	}
	placed, err := u.importer.placeUnit(ctx, request, unit, identified.WorkID, identified.Plan.upgrade, u.importer.picked(request))
	switch {
	case errors.Is(err, errNothingToPlace):
		return nil, batch.ErrNothingToPlace
	case errors.Is(err, errDuplicate):
		return nil, &batch.SkipError{Reason: batch.ReasonDuplicate}
	case errors.Is(err, errUnnamed):
		// The files are good; only the episode cannot be told from any name.
		return nil, &batch.HoldError{Reason: "which episode this is could not be told from its name"}
	}
	return placed, err
}

var _ batch.HeldCommitter = Importer{}

// ErrNotASeriesID is a named work whose id is not one of a series source.
var ErrNotASeriesID = media.ErrNotAWorkID

// CommitHeld implements batch.HeldCommitter: the unit goes to the series named, else the one it resolved to.
func (i Importer) CommitHeld(ctx context.Context, request batch.HeldRequest) (library.Placement, error) {
	ctx, created := media.WithCreatedWorks(ctx)
	workID := request.WorkID
	// A choice between readings names the episodes, not another series.
	var chosen []string
	if request.As != nil && request.As.Provider == ProviderContinued {
		_, group, parts, ok := ReadContinued(request.As.ExternalID)
		if !ok {
			return library.Placement{}, fmt.Errorf("%w: %q", ErrNotASeriesID, request.As.ExternalID)
		}
		for _, number := range parts {
			chosen = append(chosen, MediaRef(group, number))
		}
		request.As = nil
	}
	if request.As != nil {
		id, err := strconv.ParseInt(request.As.ExternalID, 10, 64)
		if err != nil || id <= 0 {
			return library.Placement{}, fmt.Errorf("%w: %q", ErrNotASeriesID, request.As.ExternalID)
		}
		var ids IDs
		switch request.As.Provider {
		case ProviderTVDB:
			ids.TVDB = id
		case ProviderTMDB:
			ids.TMDB = id
		default:
			return library.Placement{}, fmt.Errorf("%w: %s %q", ErrNotASeriesID, request.As.Provider, request.As.ExternalID)
		}
		if i.config.Exclusions != nil {
			if err := i.config.Exclusions.Allow(ctx, MediaType, request.As.Provider, request.As.ExternalID); err != nil {
				return library.Placement{}, err
			}
		}
		resolver := i.config.Resolver
		workID, err = findOrAddSeries(ctx, resolver.Service, resolver.Categories, resolver.DefaultProfileID, request.CategoryID, ids, resolver.Enrich)
		if err != nil {
			return library.Placement{}, err
		}
	}
	if workID <= 0 {
		return library.Placement{}, batch.ErrUnresolved
	}
	var upgrade bool
	if request.AcquisitionID != nil {
		seeded, upgradable, err := i.seedSeries(ctx, *request.AcquisitionID)
		if err != nil {
			return library.Placement{}, fmt.Errorf("tv import: read the download's target: %w", err)
		}
		upgrade = upgradable && workID == seeded
	}
	placeRequest := batch.Request{SessionID: request.SessionID, CategoryID: request.CategoryID, SourcePath: request.SourcePath}
	if request.AcquisitionID != nil {
		var err error
		if placeRequest.ReleaseTitle, placeRequest.ExpectedParts, err = i.grabbed(ctx, *request.AcquisitionID); err != nil {
			return library.Placement{}, fmt.Errorf("tv import: read the download's release: %w", err)
		}
	}
	// A person's own choice settles the file's readings whatever the release was, a season pack included.
	picked := i.picked(placeRequest)
	if chosen != nil {
		placeRequest.ExpectedParts, picked = chosen, chosen
	}
	placed, err := i.placeUnit(ctx, placeRequest, request.Unit, workID, upgrade, picked)
	if err != nil || placed == nil {
		if created.Created(workID) {
			_, _ = i.config.Identity.ReleaseUnplacedWork(ctx, workID)
		}
		if err == nil || errors.Is(err, errNothingToPlace) || errors.Is(err, errDuplicate) {
			return library.Placement{}, batch.ErrNothingToPlace
		}
		return library.Placement{}, err
	}
	placed.WorkCreated = placed.WorkCreated || (created.Created(workID) && placed.WorkID == workID)
	i.afterPlacing(ctx, request.CategoryID, workID)
	return *placed, nil
}

func (i Importer) afterPlacing(ctx context.Context, categoryID, workID int64) {
	if i.config.AfterPlacing != nil {
		i.config.AfterPlacing(ctx, categoryID, workID)
	}
}

func firstMedia(unit inspect.Unit) string {
	if len(unit.Media) > 0 {
		return unit.Media[0].RelPath
	}
	return ""
}

// grabbed is the release name a download was grabbed as and the episodes it was judged to hold; both empty when the
// acquisition is gone, an error when it could not be read.
func (i Importer) grabbed(ctx context.Context, acquisitionID int64) (title string, parts []string, err error) {
	acquisition, err := i.config.Acquisitions.Get(ctx, acquisitionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return acquisition.CandidateTitle, acquisition.Parts, nil
}

// seedSeries is the series a download was grabbed for: its desired item's work; upgrade says the item was below its
// cutoff, so the download is meant to replace files it already has.
func (i Importer) seedSeries(ctx context.Context, acquisitionID int64) (workID int64, upgrade bool, err error) {
	acquisition, err := i.config.Acquisitions.Get(ctx, acquisitionID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if acquisition.DesiredItemID == nil {
		return 0, false, nil
	}
	item, err := i.config.Desired.Get(ctx, *acquisition.DesiredItemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	// A season the cutoff job has not marked yet is still COMPLETE; its below-cutoff episodes stay replaceable by the per-episode check.
	return item.WorkID, item.State == ItemStateUpgradable || item.State == "PARTIAL" || (item.State == ItemStateComplete && i.config.BelowCutoff != nil), nil
}

// picked are the episodes a grab can settle a file's readings by: those of a release naming its episodes. A season pack
// was taken by the series' own order, which says nothing about how its files are numbered.
func (i Importer) picked(request batch.Request) []string {
	if info, ok := parsetv.Parse(request.ReleaseTitle, i.config.Clock.Now()); ok && (info.FullSeason || info.MultiSeason) {
		return nil
	}
	return request.ExpectedParts
}

// settle picks between a file's readings by what its download was grabbed for, else by the file's length.
func (i Importer) settle(
	ctx context.Context, numbers numbering, info parsetv.Info, sourceAbs string, rivals [][]Key, expected []string, keys []library.PartKey,
) ([]library.PartKey, [][]Key) {
	if chosen, found := among(rivals, expected); found {
		return chosen, nil
	}
	if i.config.Probe == nil {
		return keys, rivals
	}
	measured, ok := i.config.Probe(ctx, sourceAbs)
	if !ok {
		return keys, rivals
	}
	if chosen, found := numbers.choose(rivals, info, sourceAbs, measured.Duration); found {
		return refKeys(chosen), nil
	}
	return keys, rivals
}

// screen holds one downloaded file against the checks Sonarr makes before it imports: still being unpacked, a whole
// season or one piece of an episode in a single file, a sample by its runtime, no audio track. nil lets it through.
func (i Importer) screen(ctx context.Context, sourceAbs string, small bool, info parsetv.Info, parts []library.ResolvedPart, runtimes map[string]int64) *model.Rejection {
	for _, rejection := range []*model.Rejection{rules.Unpacking(sourceAbs, false), rules.FullSeason(info.FullSeason), rules.SplitEpisode(info.SplitEpisode)} {
		if rejection != nil {
			return rejection
		}
	}
	expected := 0
	for _, part := range parts {
		expected += int(runtimes[part.MediaRef] / 60_000)
	}
	var measured mediatool.Measured
	ok := false
	if i.config.Probe != nil {
		measured, ok = i.config.Probe(ctx, sourceAbs)
	}
	if small {
		if rejection := rules.Stub(sourceAbs, expected, ok); rejection != nil {
			return rejection
		}
	}
	if i.config.Probe == nil {
		return nil
	}
	known := expected
	if expected == 0 {
		expected = defaultEpisodeMinutes
	}
	verdict := rules.Sample(rules.SampleFacts{Path: sourceAbs, Runtime: measured.Duration, Probed: ok, ExpectedMinutes: expected, Special: info.Special})
	if verdict == rules.VerdictSample {
		return rules.WithLengths(rules.RejectSample(verdict, false), measured.Duration, known)
	}
	// A file ffprobe could not read is let through, unlike Sonarr, which waits: the tool is optional here.
	audioStreams := 0
	if measured.AudioCodec != "" {
		audioStreams = 1
	}
	return rules.HasAudio(ok && measured.VideoCodec != "", audioStreams)
}

// refuseWorse is the rejection for a file that would only replace owned files it does not strictly beat; a file that also
// brings an episode the series lacks is never refused, and one the probe cannot read is left to the cutoff check.
func (i Importer) refuseWorse(
	ctx context.Context, categoryID int64, detail library.SeriesDetailRow, sourceAbs, releaseTitle string, parts []library.ResolvedPart, present map[string]bool,
) (*model.Rejection, error) {
	if i.config.RefuseWorse == nil || i.config.Probe == nil {
		return nil, nil
	}
	if slices.ContainsFunc(parts, func(part library.ResolvedPart) bool { return !present[part.MediaRef] }) {
		return nil, nil
	}
	measured, ok := i.config.Probe(ctx, sourceAbs)
	if !ok {
		return nil, nil
	}
	var refusal *model.Rejection
	for _, part := range parts {
		for _, episode := range detail.Episodes {
			if episode.MediaRef != part.MediaRef || episode.File == nil {
				continue
			}
			itemID := int64(0)
			for _, season := range detail.Summary.Seasons {
				if season.Number == episode.Season {
					itemID = season.DesiredItemID
				}
			}
			rejection, err := i.config.RefuseWorse(ctx, categoryID, itemID, measured, sourceAbs, releaseTitle, *episode.File)
			if err != nil {
				return nil, err
			}
			if rejection == nil {
				return nil, nil
			}
			refusal = rejection
		}
	}
	return refusal, nil
}

// defaultEpisodeMinutes is what Sonarr assumes an episode runs when nothing says.
const defaultEpisodeMinutes = 45

// errUnnamed is a unit whose files are wanted but whose episode no name, folder or release title tells.
var errUnnamed = errors.New("tv: the episode of the unit's files cannot be told from any name")

var errNothingToPlace = errors.New("tv: no file of the unit covers an episode that is wanted")

// errDuplicate is a unit whose files all show pictures the series holds already, in a file that needs no replacing.
var errDuplicate = errors.New("tv: every file of the unit is a copy of one the series holds")

// fileEpisodes is one video file and the episodes it covers.
type fileEpisodes struct {
	media inspect.File
	info  parsetv.Info
	parts []library.ResolvedPart
	// replacing says the file is for an episode that already has one.
	replacing bool
	// hash is the file's phash when the duplicate check took it, kept with the placed file for the next download.
	hash *uint64
}

// btoi orders the full-sized videos first.
func btoi(small bool) int {
	if small {
		return 1
	}
	return 0
}

// countVideos counts the unit's videos; small ones beside a full-sized one are samples and do not count.
func countVideos(unit inspect.Unit) int {
	videos := 0
	for _, media := range unit.Media {
		if !media.Small {
			videos++
		}
	}
	if videos == 0 {
		return len(unit.Media)
	}
	return videos
}

// nameFromRelease reads the episode of an unnamed file from the download's folder, then from the release title it was grabbed as.
func (i Importer) nameFromRelease(request batch.Request, media inspect.File, now time.Time) (parsetv.Info, bool) {
	if info, ok := parsetv.ParsePath(path.Join(request.FolderName(), media.RelPath), now); ok {
		i.logger.Info("tv import: episode named by the download folder", slog.String("file", media.RelPath))
		return info, true
	}
	if request.ReleaseTitle != "" {
		if info, ok := parsetv.Parse(request.ReleaseTitle, now); ok {
			i.logger.Info("tv import: episode named by the release title", slog.String("file", media.RelPath))
			return info, true
		}
	}
	return parsetv.Info{}, false
}

// Why a video of a placed unit stayed in the source (library.LeftFile).
const (
	leftUnnumbered = "unnumbered"
	leftUnclear    = "numbering_unclear"
	leftNotListed  = "not_listed"
	leftHeld       = "already_held"
	leftRefused    = "refused"
)

// placeUnit names and places the unit's files; picked are the episodes that settle a file's readings.
func (i Importer) placeUnit(ctx context.Context, request batch.Request, unit inspect.Unit, workID int64, upgrade bool, picked []string) (*library.Placement, error) {
	now := i.config.Clock.Now()
	i.config.Probe = works.ProbedOnce(i.config.Probe)
	detail, err := i.config.Reader.GetOf(ctx, MediaType, request.CategoryID, workID, now)
	if err != nil {
		return nil, fmt.Errorf("series %d: %w", workID, err)
	}
	present := map[string]bool{}
	replaceable := map[string]bool{}
	runtimes := make(map[string]int64, len(detail.Episodes))
	for _, episode := range detail.Episodes {
		runtimes[MediaRef(episode.Season, episode.Number)] = episode.RuntimeMs
		if episode.Present {
			ref := MediaRef(episode.Season, episode.Number)
			present[ref] = true
			replaceable[ref] = upgrade && episode.File != nil && (i.config.BelowCutoff == nil || i.config.BelowCutoff(request.CategoryID, *episode.File))
		}
	}

	numbers := newNumbering(detail.Episodes, i.config.Clock.Now())
	titles := titlesOf(detail.Episodes)
	var undecided [][]Key
	var files []fileEpisodes
	var rejections []model.Rejection
	var totalBytes int64
	duplicates, unparsed := 0, 0
	// Only a unit with a single video file can take its episode from the job folder or the release name; for a
	// season pack of obfuscated files nothing can be inferred.
	single := countVideos(unit) == 1 || len(unit.Media) == 1
	checks := i.prepareHeldChecks(ctx, request.SourcePath, workID, unit, single, now)
	// A small video beside a full-sized one is its clip unless it names an episode no full-sized file does.
	ordered := slices.Clone(unit.Media)
	slices.SortStableFunc(ordered, func(a, b inspect.File) int { return cmp.Compare(btoi(a.Small), btoi(b.Small)) })
	hasFull := len(ordered) > 0 && !ordered[0].Small
	relPaths := make([]string, len(ordered))
	for index, media := range ordered {
		relPaths[index] = media.RelPath
	}
	together := bareUnitOf(detail, relPaths, nil, request.FolderName(), now)
	named := map[string]bool{}
	var left []library.LeftFile
	leave := func(media inspect.File, reason string) {
		if !media.Small && filekind.IsFeature(media.RelPath) {
			left = append(left, library.LeftFile{RelPath: media.RelPath, Reason: reason})
		}
	}
	for _, media := range ordered {
		clip := hasFull && media.Small
		info, ok := parsetv.ParsePath(media.RelPath, now)
		if !ok && single {
			info, ok = i.nameFromRelease(request, media, now)
		}
		if !ok {
			unparsed++
			leave(media, leftUnnumbered)
			continue
		}
		keys, rivals := numbers.read(info, media.RelPath, 0)
		if reading, others, applies := numbers.bare(together, info, media.RelPath); applies {
			keys, rivals = refKeys(reading), others
		}
		if moved, taught := learnedNumbers(ctx, i.config.Recall, request.CategoryID, workID, info, detail.Episodes, now); taught {
			keys, rivals = moved, nil
		}
		own, titled := titles.outranksNumber(media.RelPath, keys)
		// A person's own placing of this group's numbers outranks what a title says.
		if _, taught := learnedNumbers(ctx, i.config.Recall, request.CategoryID, workID, info, detail.Episodes, now); titled && !taught {
			keys, rivals = own, nil
		}
		if rivals != nil {
			keys, rivals = i.settle(ctx, numbers, info, path.Join(request.SourcePath, media.RelPath), rivals, picked, keys)
		}
		if rivals != nil {
			undecided = rivals
			rejections = append(rejections, numbers.ambiguity(rivals))
			leave(media, leftUnclear)
			continue
		}
		parts, _, err := i.config.Series.ResolveParts(ctx, workID, keys)
		if err != nil {
			return nil, err
		}
		if clip && !slices.ContainsFunc(parts, func(part library.ResolvedPart) bool { return !named[part.MediaRef] }) {
			continue
		}
		if !media.Small {
			for _, part := range parts {
				named[part.MediaRef] = true
			}
		}
		sourceAbs := path.Join(request.SourcePath, media.RelPath)
		replaceableHere := replaceable
		hash, copied, err := i.heldCopy(ctx, request.CategoryID, workID, sourceAbs, media.SizeBytes, detail.Episodes, parts, checks)
		if err != nil {
			return nil, err
		}
		if copied != nil {
			i.logger.Info("tv import: file is a copy of an episode the series holds", slog.String("file", media.RelPath), slog.Any("episodes", copied.refs))
			if !copied.replaceable {
				duplicates++
				leave(media, leftHeld)
				continue
			}
			parts = copied.parts
			replaceableHere = map[string]bool{}
			for _, part := range parts {
				replaceableHere[part.MediaRef] = true
			}
		}
		// An upgrade brings a second file for an episode below the cutoff; the cutoff check keeps the better one once both
		// are measured.
		// A file its title puts on an episode already held is kept beside it, as a scan keeps it; the Duplicates list offers the choice.
		fresh := slices.DeleteFunc(slices.Clone(parts), func(part library.ResolvedPart) bool {
			return present[part.MediaRef] && !replaceableHere[part.MediaRef] && !titled
		})
		if len(fresh) == 0 {
			if len(parts) == 0 {
				leave(media, leftNotListed)
			} else {
				leave(media, leftHeld)
			}
			continue
		}
		if rejection := notInGrabbedRelease(request.ExpectedParts, fresh); rejection != nil {
			rejections = append(rejections, *rejection)
			leave(media, leftRefused)
			continue
		}
		replacing := slices.ContainsFunc(fresh, func(part library.ResolvedPart) bool { return present[part.MediaRef] })
		if replacing {
			if rejection, err := i.refuseWorse(ctx, request.CategoryID, detail, sourceAbs, request.ReleaseTitle, fresh, present); err != nil {
				return nil, err
			} else if rejection != nil {
				rejections = append(rejections, *rejection)
				leave(media, leftRefused)
				continue
			}
		}
		if rejection := i.screen(ctx, sourceAbs, media.Small, info, fresh, runtimes); rejection != nil {
			rejections = append(rejections, *rejection)
			leave(media, leftRefused)
			continue
		}
		files = append(files, fileEpisodes{media: media, info: info, parts: fresh, replacing: replacing, hash: hash})
		totalBytes += media.SizeBytes
	}
	if len(files) == 0 {
		if undecided != nil && duplicates == 0 && !slices.ContainsFunc(rejections, func(r model.Rejection) bool { return r.Rule != model.RuleAmbiguousNumbering }) {
			return nil, &batch.HoldError{
				Reason:     "which episode this is differs between the series' orderings: " + rejections[0].Wanted + " or " + rejections[0].Got,
				Candidates: numbers.choices(detail.IDs[ProviderTVDB], undecided),
			}
		}
		if len(rejections) > 0 {
			return nil, &batch.RejectedError{MediaType: "tv", Rejections: rejections}
		}
		if duplicates > 0 {
			return nil, errDuplicate
		}
		if unparsed > 0 {
			return nil, errUnnamed
		}
		return nil, errNothingToPlace
	}

	names, fileManagement := i.namingFor(request.CategoryID)
	category, _ := i.config.Categories.Category(request.CategoryID)
	if err := titleWait(settings.EpisodeTitleRequired(settings.GetCategory(category, EpisodeTitleRequiredKey)), files, airedAt(detail.Episodes), now); err != nil {
		return nil, err
	}

	toCheck := make([]placer.File, len(files))
	for index, file := range files {
		toCheck[index] = placer.File{RelPath: file.media.RelPath, SizeBytes: file.media.SizeBytes}
	}
	hashes, err := i.placer.CheckBlocked(ctx, request.SourcePath, toCheck)
	if err != nil {
		return nil, err
	}
	destRoot, err := i.placer.ChooseRoot(ctx, request.CategoryID, workID, affinityKey(detail.Summary.Title), totalBytes)
	if err != nil {
		return nil, err
	}
	methods := i.placer.Methods(request.Ladder)

	placed := make([]placedEpisode, 0, len(files))
	var registered []library.RegisteredFile
	undo := func(cause error) (*library.Placement, error) {
		return nil, errors.Join(cause, i.placer.Undo(placedFiles(placed)), i.config.Physical.Unregister(context.WithoutCancel(ctx), registered))
	}
	seriesOf := names.SeriesFolders()
	home := i.seriesHomeOn(ctx, workID, destRoot.ID, seriesOf)
	for index, file := range files {
		naming := episodeNaming(detail, file, works.NameFactsOf(ctx, i.config.Probe, path.Join(request.SourcePath, file.media.RelPath)))
		destRel, _, err := names.RenderEpisode(naming, file.media.RelPath)
		if err != nil {
			return undo(fmt.Errorf("name %q: %w", file.media.RelPath, err))
		}
		destRel = inSeriesHome(destRel, home, seriesOf)
		sourceAbs := path.Join(request.SourcePath, file.media.RelPath)
		// Two files of one episode are both kept, as a scan keeps them; the second must not fail the whole unit.
		if file.replacing || slices.ContainsFunc(placed, func(one placedEpisode) bool { return strings.EqualFold(one.Rel, destRel) }) {
			destRel = i.placer.FreeName(destRoot.Path, destRel)
		} else if destRel, err = i.placer.Destination(ctx, destRoot.Path, destRel, sourceAbs, file.media.SizeBytes); err != nil {
			return undo(err)
		}
		destAbs := path.Join(destRoot.Path, destRel)
		method, err := mover.PlaceOneOnDisk(ctx, i.config.FS, sourceAbs, destAbs, file.media.SizeBytes, methods)
		if err != nil {
			return undo(fmt.Errorf("place %q: %w", file.media.RelPath, err))
		}
		placed = append(placed, placedEpisode{Placed: placer.Placed{Source: sourceAbs, Dest: destAbs, Size: file.media.SizeBytes, Method: method, Rel: destRel, Hash: hashes[index]}, file: file})
		if method != mover.PlaceSymlink {
			i.placer.Finish(destRoot, destAbs, fileManagement, firstAirDate(file.parts))
		}
	}

	physical := make([]library.PhysicalFile, len(placed))
	for index, p := range placed {
		physical[index] = library.PhysicalFile{RelPath: p.Rel, SizeBytes: p.Size, QuickHash: p.Hash, FirstSeenAt: now}
	}
	registered, err = i.config.Physical.RegisterBatch(ctx, destRoot.ID, physical)
	if err != nil {
		return undo(fmt.Errorf("register placed files: %w", err))
	}
	for index, p := range placed {
		if p.file.hash != nil {
			i.keepHash(ctx, registered[index].MediaObjectID, *p.file.hash)
		}
	}
	links := make([]library.SeriesFileLink, len(placed))
	for index, p := range placed {
		keys := make([]library.PartKey, len(p.file.parts))
		for k, part := range p.file.parts {
			keys[k] = library.PartKey{MediaRef: part.MediaRef}
		}
		links[index] = library.SeriesFileLink{MediaObjectID: registered[index].MediaObjectID, Parts: keys}
	}
	attachment, err := i.config.Series.AttachFiles(ctx, now, workID, destRoot.ID, links)
	if err != nil {
		return undo(err)
	}
	if attachment.Shared > 0 && i.config.SharedFiles != nil {
		if err := i.config.SharedFiles(ctx); err != nil {
			i.logger.Warn("tv import: shared episodes pass not queued", slog.Any("error", err))
		}
	}

	placement := &library.Placement{WorkID: workID}
	placement.Extras, placement.Left = i.placeExtras(ctx, workID, request.CategoryID, request.SourcePath, destRoot, unit, placed, methods)
	placement.Left = append(left, placement.Left...)
	for index, p := range placed {
		placement.MediaObjectIDs = append(placement.MediaObjectIDs, registered[index].MediaObjectID)
		placement.LibraryPathIDs = append(placement.LibraryPathIDs, registered[index].LibraryPathID)
		placement.TransferMethods = append(placement.TransferMethods, string(p.Method))
	}
	return placement, nil
}

// keepHash stores a placed file's phash so the next download is compared with it; a failure only costs that.
func (i Importer) keepHash(ctx context.Context, mediaObjectID int64, phash uint64) {
	if err := i.config.Physical.SetVideoPhash(ctx, mediaObjectID, phash, i.config.Clock.Now()); err != nil {
		i.logger.Warn("tv import: could not keep a file's phash", slog.Int64("media_object_id", mediaObjectID), slog.Any("error", err))
	}
}

// copyOf is the episodes of the series a downloaded file turned out to be, and whether it may replace the file that holds them.
type copyOf struct {
	refs        []string
	parts       []library.ResolvedPart
	replaceable bool
}

// duplicateCheckOn says the duplicate check can run and is switched on.
func (i Importer) duplicateCheckOn() bool {
	return i.config.Fingerprint != nil && i.config.SameVideos != nil && (i.config.DuplicateCheck == nil || i.config.DuplicateCheck())
}

// fingerprint is one downloaded file's pictures; ok is false when they could not be read.
type fingerprint struct {
	hash       uint64
	durationMs int64
	ok         bool
}

// heldChecks is what a unit's duplicate checks share: the files' pictures, read ahead several at a time, and the
// series' held hashes, read once.
type heldChecks struct {
	fingerprints map[string]fingerprint
	same         func(phash uint64, durationMs int64) []int64
}

// prepareHeldChecks fingerprints the unit's files that will be checked, up to ParallelFiles at once, and loads the
// series' hashes once; a unit of one file, or a check that is off, prepares nothing.
func (i Importer) prepareHeldChecks(ctx context.Context, sourcePath string, workID int64, unit inspect.Unit, single bool, now time.Time) *heldChecks {
	checks := &heldChecks{}
	if !i.duplicateCheckOn() || len(unit.Media) < 2 {
		return checks
	}
	if i.config.SeriesVideos != nil {
		if same, err := i.config.SeriesVideos(ctx, workID); err == nil {
			checks.same = same
		}
	}
	var wanted []string
	for _, media := range unit.Media {
		if _, ok := parsetv.ParsePath(media.RelPath, now); ok || single {
			wanted = append(wanted, media.RelPath)
		}
	}
	checks.fingerprints = make(map[string]fingerprint, len(wanted))
	workers := 1
	if i.config.ParallelFiles != nil {
		workers = max(1, i.config.ParallelFiles())
	}
	shown := make([]fingerprint, len(wanted))
	parallel.Do(ctx, len(wanted), workers, func(ctx context.Context, n int) error {
		shown[n].hash, shown[n].durationMs, shown[n].ok = i.config.Fingerprint(ctx, path.Join(sourcePath, wanted[n]))
		return nil
	})
	for n, rel := range wanted {
		checks.fingerprints[path.Join(sourcePath, rel)] = shown[n]
	}
	return checks
}

// heldCopy reads a downloaded file's pictures and finds the file of the series that shows the same and covers an episode
// the file is named as; nil when the check is off, cannot read the file or finds none. hash is the file's pictures
// whenever they were read.
func (i Importer) heldCopy(ctx context.Context, categoryID, workID int64, sourceAbs string, sourceBytes int64, episodes []library.SeriesEpisode, named []library.ResolvedPart, checks *heldChecks) (*uint64, *copyOf, error) {
	if !i.duplicateCheckOn() {
		return nil, nil, nil
	}
	shown, ok := checks.fingerprints[sourceAbs]
	if !ok {
		var found bool
		shown.hash, shown.durationMs, found = i.config.Fingerprint(ctx, sourceAbs)
		if !found {
			return nil, nil, nil
		}
	} else if !shown.ok {
		return nil, nil, nil
	}
	hash := shown.hash
	var same []int64
	if checks.same != nil {
		same = checks.same(hash, shown.durationMs)
	} else {
		var err error
		if same, err = i.config.SameVideos(ctx, workID, hash, shown.durationMs); err != nil {
			return nil, nil, err
		}
	}
	namedRefs := map[string]bool{}
	for _, part := range named {
		namedRefs[part.MediaRef] = true
	}
	for _, held := range same {
		var refs []string
		var file *library.EpisodeFile
		namesHeld := false
		for _, episode := range episodes {
			if episode.Present && episode.File != nil && episode.File.MediaObjectID == held {
				refs = append(refs, MediaRef(episode.Season, episode.Number))
				namesHeld = namesHeld || namedRefs[refs[len(refs)-1]]
				file = episode.File
			}
		}
		// Episodes of one series sharing an opening and a length hash alike (plan T25): a picture never renames a file.
		if file == nil || !namesHeld {
			continue
		}
		keys := make([]library.PartKey, len(refs))
		for k, ref := range refs {
			keys[k] = library.PartKey{MediaRef: ref}
		}
		parts, _, err := i.config.Series.ResolveParts(ctx, workID, keys)
		if err != nil {
			return nil, nil, err
		}
		// The same pictures at the same size are the same file: nothing to upgrade to.
		below := (i.config.BelowCutoff == nil || i.config.BelowCutoff(categoryID, *file)) && sourceBytes != file.SizeBytes
		return &hash, &copyOf{refs: refs, parts: parts, replaceable: below}, nil
	}
	return &hash, nil, nil
}

// seriesHomeOn is the folder the series' held episodes already sit in on one root, "" when there is none.
func (i Importer) seriesHomeOn(ctx context.Context, workID, rootID int64, seriesOf folderOf) string {
	paths, err := i.config.Reader.PartPaths(ctx, workID, ProviderTVDB+":episode")
	if err != nil {
		return ""
	}
	for _, file := range paths {
		if home := seriesOf(file.RelPath); file.RootFolderID == rootID && home != "." {
			return home
		}
	}
	return ""
}

// inSeriesHome moves a rendered episode path into the series' existing folder, so a series whose folder carries an id
// keeps one folder.
func inSeriesHome(rendered, home string, seriesOf folderOf) string {
	if home == "" {
		return rendered
	}
	folder := seriesOf(rendered)
	if folder == "." || folder == home {
		return rendered
	}
	return path.Join(home, strings.TrimPrefix(rendered, folder+"/"))
}

// placeExtras brings along the unit's other files that are named after a placed episode file (package placer).
func (i Importer) placeExtras(
	ctx context.Context, workID, categoryID int64, sourceRoot string, destRoot settings.RootFolder, unit inspect.Unit, placed []placedEpisode, methods []mover.PlaceMethod,
) ([]library.UnitExtra, []library.LeftFile) {
	if i.config.ExtraFiles == nil {
		return nil, nil
	}
	owners := make([]placer.Owner, len(placed))
	for index, one := range placed {
		owners[index] = placer.Owner{SourceRel: one.file.media.RelPath, DestRel: one.Rel}
	}
	extras, _, left := i.placer.Extras(ctx, placer.ExtraFiles{Extensions: i.config.ExtraFiles(categoryID), WorkID: workID, CategoryID: categoryID},
		sourceRoot, destRoot, unit.Other, owners, methods)
	return extras, left
}

func placedFiles(placed []placedEpisode) []placer.Placed {
	out := make([]placer.Placed, len(placed))
	for index, p := range placed {
		out[index] = p.Placed
	}
	return out
}

// PlacementKey is the affinity key a series' title places under, for a root chosen before its first file.
func PlacementKey(title string) string { return affinityKey(title) }

func affinityKey(title string) string {
	if key := "series:" + parsetv.CleanTitle(title); key != "series:" {
		return key
	}
	return ""
}

// firstAirDate is the air date of the first of parts that has one, zero when none does.
func firstAirDate(parts []library.ResolvedPart) time.Time {
	for _, part := range parts {
		if at, ok := airInstant(part.Date); ok {
			return at
		}
	}
	return time.Time{}
}

type placedEpisode struct {
	placer.Placed
	file fileEpisodes
}

func (i Importer) namingFor(categoryID int64) (Naming, settings.FileManagement) {
	profile, fileManagement, mayRename := works.CategoryNaming(i.config.Categories, categoryID, i.config.RenameOnImport)
	names := NamingFor(profile)
	names.RenameFiles = names.RenameFiles && mayRename
	return names, fileManagement
}

// episodeNaming gathers everything a placed file's name can draw on.
func episodeNaming(detail library.SeriesDetailRow, file fileEpisodes, measured library.NameFacts) EpisodeNaming {
	video := releasefacts.VideoNameOf(file.info.Claims, measured)
	summary := detail.Summary
	seriesType := SeriesType(summary.Fields["series_type"])
	if !seriesType.Valid() {
		seriesType = SeriesStandard
	}
	naming := EpisodeNaming{
		SeriesType: seriesType, NoSeasonFolder: summary.Fields[FieldSeasonFolder] == SeasonFoldersOff, SeriesTitle: summary.Title, SeriesYear: int(summary.Year),
		IDs:          idsOf(detail.IDs),
		QualityTitle: video.QualityTitle, Proper: file.info.Claims.Version > 1, Version: file.info.Claims.Version,
		VideoCodec: video.VideoCodec, DynamicRange: video.DynamicRange, AudioCodec: video.AudioCodec, AudioChannels: video.AudioChannels,
		AudioLanguages: video.AudioLanguages, SubtitleLangs: video.SubtitleLanguages,
		ReleaseGroup: file.info.ReleaseGroup, OriginalTitle: file.info.ReleaseTitle,
		OriginalFilename: strings.TrimSuffix(path.Base(file.media.RelPath), path.Ext(file.media.RelPath)),
	}
	parts := slices.Clone(file.parts)
	// By number: as text, episode 100 would sort before episode 99.
	slices.SortFunc(parts, func(a, b library.ResolvedPart) int {
		aSeason, aEpisode := splitRef(a.MediaRef)
		bSeason, bEpisode := splitRef(b.MediaRef)
		return cmp.Or(cmp.Compare(aSeason, bSeason), cmp.Compare(aEpisode, bEpisode))
	})
	absolutes := make(map[string]int, len(detail.Episodes))
	for _, episode := range detail.Episodes {
		if absolute, err := strconv.Atoi(episode.Absolute); err == nil && absolute > 0 {
			absolutes[episode.MediaRef] = absolute
		}
	}
	for _, part := range parts {
		season, number := splitRef(part.MediaRef)
		naming.Season = season
		naming.Episodes = append(naming.Episodes, EpisodeNumbering{Number: number, Absolute: absolutes[part.MediaRef], Title: part.Title})
		if naming.AirDate == "" {
			naming.AirDate = part.Date
		}
	}
	if file.info.AirDate != "" {
		naming.SeriesType = SeriesDaily
		naming.AirDate = file.info.AirDate
	}
	return naming
}

func splitRef(ref string) (season, episode int) {
	head, tail, _ := strings.Cut(ref, ":")
	season, _ = strconv.Atoi(strings.TrimPrefix(head, "s"))
	episode, _ = strconv.Atoi(strings.TrimPrefix(tail, "e"))
	return season, episode
}

func idsOf(ids map[string]string) IDs {
	var out IDs
	out.TVDB, _ = strconv.ParseInt(ids[ProviderTVDB], 10, 64)
	out.TVmaze, _ = strconv.ParseInt(ids[ProviderTVmaze], 10, 64)
	out.TMDB, _ = strconv.ParseInt(ids[ProviderTMDB], 10, 64)
	out.IMDb = ids[ProviderIMDb]
	return out
}

// notInGrabbedRelease says no to episodes the grabbed release was not judged to hold; a download that names no
// episodes (a manual import, an old row) expects anything.
func notInGrabbedRelease(expected []string, found []library.ResolvedPart) *model.Rejection {
	if len(expected) == 0 {
		return nil
	}
	var grabbed, got []int
	for _, ref := range expected {
		if season, number, ok := ParseMediaRef(ref); ok {
			grabbed = append(grabbed, season*1000+number)
		}
	}
	for _, part := range found {
		if season, number, ok := ParseMediaRef(part.MediaRef); ok {
			got = append(got, season*1000+number)
		}
	}
	return rules.NotInRelease(grabbed, got, false)
}

// ReleaseFactsOf reads a release name for the facts an import keeps with the files it brought (QUAL-1); false when it says none.
func (Importer) ReleaseFactsOf(title string) (batch.ReleaseFacts, bool) {
	claims, group := parsetv.ParseClaims(title), parsetv.ParseReleaseGroup(title)
	if !claims.HasQuality() && group == "" {
		return batch.ReleaseFacts{}, false
	}
	return batch.ReleaseFacts{Source: releasefacts.Source(claims), Group: group, Revision: max(claims.Version, 1)}, true
}
