package works

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// UnitPlacer is a media type's part of an import that places one work per download: which one a person named, and how
// its files are placed.
type UnitPlacer interface {
	// ResolveNamed is the work a person named for a held unit, 0 when none of the library is; an error refuses the name.
	ResolveNamed(ctx context.Context, categoryID int64, named batch.Named) (int64, error)
	// Place places the unit's files as the work's: batch.ErrNothingToPlace when none adds anything, a
	// *batch.RejectedError when the import rules refuse them.
	Place(ctx context.Context, request batch.Request, unit inspect.Unit, workID int64, upgrade bool) (*library.Placement, error)
}

// HeldNamer is a UnitPlacer that can resolve a name a person gave a held unit from the unit's own files, for a work (a
// podcast show) that its id alone cannot create; handled is false for a name it leaves to ResolveNamed.
type HeldNamer interface {
	ResolveNamedHeld(ctx context.Context, request batch.HeldRequest, named batch.Named) (workID int64, handled bool, err error)
}

// TargetChecker is a Matcher that can prove a unit is another work than the one its download was grabbed for; false
// when it cannot, which leaves the unit to the grabbed work.
type TargetChecker interface {
	OtherThan(ctx context.Context, request batch.MatchRequest, unit inspect.Unit, wanted int64) (batch.UnitMatch, bool)
}

// ImporterConfig is what an Importer needs; Logger and AfterPlacing are optional.
type ImporterConfig struct {
	// MediaType prefixes what is logged.
	MediaType string
	// Noun is what the type calls its work in the Review queue's reason ("no film of the library was found in it").
	Noun string
	// Matcher is the type's IDENTIFY, the one its library scan asks in place.
	Matcher batch.Matcher
	// Adder is ENSURE for a work the match names by provider id and the library does not hold yet.
	Adder batch.WorkAdder
	Units UnitPlacer
	// Names splits a folder holding two works, read from FS; the zero value keeps every folder whole.
	Names NameSplit
	FS    fsx.FS
	// Recall leaves out of an import the files a person took off a work; the zero value leaves out none.
	Recall       batch.Recall
	Acquisitions batch.AcquisitionSource
	Desired      library.Desired
	Identity     library.Identity
	Logger       *slog.Logger
	// AfterPlacing is told of each work an import placed files of.
	AfterPlacing func(ctx context.Context, categoryID, workID int64)
}

// Importer is the batch importer of movies, adult scenes, books and audiobooks: a download holds one work, found from
// what it was grabbed for or else from its names. What it cannot place waits in the Review queue.
type Importer struct {
	config ImporterConfig
	logger *slog.Logger
}

// NewImporter builds the importer.
func NewImporter(config ImporterConfig) Importer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Importer{config: config, logger: logger}
}

var (
	_ batch.Importer      = Importer{}
	_ batch.HeldCommitter = Importer{}
	_ batch.NameEvidence  = Importer{}
)

// MatchUnits implements batch.Matcher: the type's own.
func (i Importer) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return i.config.Matcher.MatchUnits(ctx, request)
}

// ImportBatch implements batch.Importer through the one import pipeline.
func (i Importer) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	return Pipeline[singleWork]{Type: singleWorkUnits{i}, MediaType: i.config.MediaType, Logger: i.logger, AfterPlacing: i.config.AfterPlacing, Releaser: i.config.Identity, Known: i.config.Identity}.ImportBatch(ctx, request)
}

// singleWork is PLACE's plan for a unit of one work: whether it may add a better version of what is held.
type singleWork struct {
	upgrade bool
}

// singleWorkUnits is the Importer's part of the pipeline.
type singleWorkUnits struct {
	importer Importer
}

var (
	_ UnitType[singleWork] = singleWorkUnits{}
	_ Ensurer              = singleWorkUnits{}
)

// IdentifyBatch implements UnitType: the work the download was grabbed for, else each unit's own match.
func (u singleWorkUnits) IdentifyBatch(ctx context.Context, request batch.Request) (IdentifiedBatch[singleWork], error) {
	i := u.importer
	var seeded int64
	var upgrade bool
	if request.AcquisitionID != nil {
		var err error
		if seeded, upgrade, err = i.seeded(ctx, *request.AcquisitionID); err != nil {
			return IdentifiedBatch[singleWork]{}, fmt.Errorf("%s import: read the download's target: %w", i.config.MediaType, err)
		}
	} else if request.ItemID != nil {
		item, err := i.config.Desired.Get(ctx, *request.ItemID)
		if err != nil {
			return IdentifiedBatch[singleWork]{}, fmt.Errorf("%s import: read the wanted item: %w", i.config.MediaType, err)
		}
		seeded = item.WorkID
	}
	var matches []batch.UnitMatch
	if others := i.otherWorks(ctx, request, seeded); others != nil {
		seeded, upgrade, matches = 0, false, others
	} else if seeded == 0 {
		matches = i.MatchUnits(ctx, batch.MatchRequestOf(request, false))
	}
	units := make([]Identified[singleWork], len(request.Units))
	for index := range request.Units {
		decision := library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitQueue, Reason: "no " + i.config.Noun + " of the library was found in it"}
		workID, candidates := seeded, []model.Identification(nil)
		var external *model.ExternalID
		if seeded == 0 && index < len(matches) {
			workID, external, candidates = matches[index].WorkID, matches[index].External, matches[index].Candidates
		}
		if workID <= 0 && external != nil && !external.Local() && i.config.Adder != nil {
			decision.Decision, decision.Reason, decision.Confidence = library.UnitCommit, "", 1
			RecordLead(&decision, matches[index])
			units[index] = Identified[singleWork]{Decision: decision, External: external}
			continue
		}
		if workID <= 0 {
			decision.Confidence, decision.CandidatesJSON = batch.BestConfidence(candidates), library.CandidatesJSON(candidates)
			decision.Reason = batch.HeldReason(candidates, decision.Reason)
			units[index] = Identified[singleWork]{Decision: decision}
			continue
		}
		decision.Decision, decision.Reason, decision.Confidence, decision.WorkID = library.UnitCommit, "", 1, &workID
		if seeded == 0 && index < len(matches) {
			RecordLead(&decision, matches[index])
		}
		units[index] = Identified[singleWork]{
			Decision: decision, WorkID: workID, Asserted: seeded != 0, Plan: singleWork{upgrade: upgrade && workID == seeded},
		}
	}
	skipClips(request.Units, units)
	// Every unit of a tracked download is the seeded work, so the first one placed wins: the largest goes first.
	return IdentifiedBatch[singleWork]{Units: units, Order: visitOrder(request.Units, seeded != 0)}, nil
}

// otherWorks is what each unit is when every full one proves to be another work than the wanted, else nil: with one that
// may be the wanted work, as in a pack, the download stays with what it was grabbed for.
func (i Importer) otherWorks(ctx context.Context, request batch.Request, wanted int64) []batch.UnitMatch {
	checker, able := i.config.Matcher.(TargetChecker)
	if !able || wanted == 0 {
		return nil
	}
	question := batch.MatchRequestOf(request, false)
	others := make([]batch.UnitMatch, len(request.Units))
	proved := false
	for index, unit := range request.Units {
		if len(unit.Media) == 0 || !slices.ContainsFunc(unit.Media, func(file inspect.File) bool { return !file.Small }) {
			continue
		}
		match, other := checker.OtherThan(ctx, question, unit, wanted)
		if !other {
			return nil
		}
		others[index], proved = match, true
	}
	if !proved {
		return nil
	}
	return others
}

// PlaceUnit implements UnitType: the type's own placing of the unit as its work.
func (u singleWorkUnits) PlaceUnit(ctx context.Context, request batch.Request, unit inspect.Unit, identified Identified[singleWork]) (*library.Placement, error) {
	unit, refused := u.importer.config.Recall.Unrefused(ctx, request.CategoryID, unit, identified.WorkID)
	if len(unit.Media) == 0 && refused != nil {
		return nil, &batch.RejectedError{MediaType: u.importer.config.MediaType, Rejections: refused}
	}
	return u.importer.config.Units.Place(ctx, request, unit, identified.WorkID, identified.Plan.upgrade)
}

// EnsureUnit implements Ensurer: the film, scene or book the unit resolved to is added now, after the preview and the names stage.
func (u singleWorkUnits) EnsureUnit(ctx context.Context, request batch.Request, unit inspect.Unit, external model.ExternalID) (int64, bool, error) {
	// A work its id alone cannot create is added from the unit's own files, as when a person commits it.
	if held, ok := u.importer.config.Units.(HeldNamer); ok {
		watching, created := media.WithCreatedWorks(ctx)
		workID, handled, err := held.ResolveNamedHeld(watching, batch.HeldRequest{
			SessionID: request.SessionID, CategoryID: request.CategoryID, SourcePath: request.SourcePath, Loose: request.Loose, Unit: unit,
		}, batch.Named{Provider: external.Provider, ExternalID: external.ExternalID})
		if handled || err != nil {
			return workID, created.Created(workID), err
		}
	}
	return u.importer.config.Adder.EnsureWork(ctx, request.CategoryID, external, request.Unknown.Monitor)
}

// skipClips leaves out what matches no work and is only small videos, where the same folder holds an identified full one.
func skipClips[P any](units []inspect.Unit, identified []Identified[P]) {
	full := map[string]bool{}
	for index, unit := range units {
		for _, file := range unit.Media {
			if identified[index].Decision.Decision == library.UnitCommit && !file.Small {
				full[path.Dir(file.RelPath)] = true
			}
		}
	}
	for index, unit := range units {
		decision := &identified[index].Decision
		if decision.Decision != library.UnitQueue || len(unit.Media) == 0 || slices.ContainsFunc(unit.Media, func(file inspect.File) bool { return !file.Small }) {
			continue
		}
		if full[path.Dir(unit.Media[0].RelPath)] {
			decision.Decision, decision.Reason = library.UnitSkip, batch.ReasonClip
		}
	}
}

// visitOrder is the order units are tried in: request order, or with several units of one seeded work the one holding
// the largest media file first, so an extra beside the film is not placed as the film. Decisions keep request order.
func visitOrder(units []inspect.Unit, seeded bool) []int {
	order := make([]int, len(units))
	for index := range order {
		order[index] = index
	}
	if seeded && len(units) > 1 {
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(largestMedia(units[b]), largestMedia(units[a])) })
	}
	return order
}

func largestMedia(unit inspect.Unit) int64 {
	var largest int64
	for _, file := range unit.Media {
		largest = max(largest, file.SizeBytes)
	}
	return largest
}

// seeded is the work a download was grabbed for; upgrade says it was below its cutoff, so the download may add a
// better version of what is held. A target that is genuinely gone leaves the download to content identification; a
// failed read is an error, so it never downgrades a tracked download.
func (i Importer) seeded(ctx context.Context, acquisitionID int64) (workID int64, upgrade bool, err error) {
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
	return item.WorkID, item.State == StateUpgradable, nil
}

// CommitHeld implements batch.HeldCommitter: the unit goes to the work named, else the one it resolved to.
func (i Importer) CommitHeld(ctx context.Context, request batch.HeldRequest) (library.Placement, error) {
	ctx, created := media.WithCreatedWorks(ctx)
	workID := request.WorkID
	if request.As != nil {
		named, handled, err := int64(0), false, error(nil)
		if held, ok := i.config.Units.(HeldNamer); ok {
			named, handled, err = held.ResolveNamedHeld(ctx, request, *request.As)
		}
		if !handled && err == nil {
			named, err = i.config.Units.ResolveNamed(ctx, request.CategoryID, *request.As)
		}
		if err != nil {
			return library.Placement{}, err
		}
		workID = named
	}
	if workID <= 0 {
		return library.Placement{}, batch.ErrUnresolved
	}
	var upgrade bool
	if request.AcquisitionID != nil {
		seeded, upgradable, err := i.seeded(ctx, *request.AcquisitionID)
		if err != nil {
			return library.Placement{}, fmt.Errorf("%s import: read the download's target: %w", i.config.MediaType, err)
		}
		upgrade = upgradable && workID == seeded
	}
	placed, err := i.config.Units.Place(ctx, batch.Request{SessionID: request.SessionID, CategoryID: request.CategoryID, SourcePath: request.SourcePath, Loose: request.Loose}, request.Unit, workID, upgrade)
	if err != nil || placed == nil {
		if created.Created(workID) {
			_, _ = i.config.Identity.ReleaseUnplacedWork(ctx, workID)
		}
		if err == nil {
			err = batch.ErrNothingToPlace
		}
		return library.Placement{}, err
	}
	placed.WorkCreated = placed.WorkCreated || (created.Created(workID) && placed.WorkID == workID)
	if i.config.AfterPlacing != nil {
		i.config.AfterPlacing(ctx, request.CategoryID, workID)
	}
	return *placed, nil
}
