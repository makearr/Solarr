package works

import (
	"cmp"
	"context"
	"errors"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
)

// Identified is IDENTIFY's answer for one unit of an import (plan/09 section 11): the type's proposal and its PLACE's plan.
type Identified[P any] struct {
	// Decision is the type's proposal: UnitCommit when sure past the request's threshold, else why the unit is not.
	Decision library.UnitDecision
	// WorkID is the library work the unit resolved to; External the provider id it resolved to when no work holds it yet.
	WorkID   int64
	External *model.ExternalID
	// Asserted is a unit of the work its download was grabbed for, which the names stage cannot overrule.
	Asserted bool
	Plan     P
}

// IdentifiedBatch is IDENTIFY's answer for a batch, parallel to its units. Order is the order PLACE visits them in,
// nil for the request's.
type IdentifiedBatch[P any] struct {
	Units []Identified[P]
	Order []int
}

// UnitType is a media type's part of the one import pipeline: IDENTIFY over a batch and PLACE of one decided unit.
// DECIDE, the preview, the names stage's veto and what a placing error means are the pipeline's.
type UnitType[P any] interface {
	IdentifyBatch(ctx context.Context, request batch.Request) (IdentifiedBatch[P], error)
	// PlaceUnit ensures the unit's work and places its files; nil and no error leaves it decided and unplaced, and an
	// error says why it was not placed (Pipeline.unplaced reads which).
	PlaceUnit(ctx context.Context, request batch.Request, unit inspect.Unit, identified Identified[P]) (*library.Placement, error)
}

// Ensurer is a UnitType whose IDENTIFY names a work the library does not hold yet by provider id (Identified.External):
// EnsureUnit adds it, after DECIDE, the preview and the names stage, so IDENTIFY changes nothing.
type Ensurer interface {
	// EnsureUnit answers the work added, or batch.Excluded for one a person removed, and whether this call created it.
	EnsureUnit(ctx context.Context, request batch.Request, unit inspect.Unit, external model.ExternalID) (workID int64, created bool, err error)
}

// Factual is a UnitType that can say what a library's rules read of a unit; without it no unit is routed by rules.
type Factual[P any] interface {
	UnitFacts(ctx context.Context, request batch.Request, unit inspect.Unit, identified Identified[P]) batch.Facts
}

// routed is the request with the library the rules put this unit in.
func (p Pipeline[P]) routed(ctx context.Context, request batch.Request, index int, identified Identified[P]) batch.Request {
	factual, ok := p.Type.(Factual[P])
	if request.Route == nil || !ok {
		return request
	}
	facts := factual.UnitFacts(ctx, request, request.Units[index], identified)
	if categoryID := request.Route(ctx, request.UnitIDs[index], facts); categoryID != 0 {
		request.CategoryID = categoryID
	}
	return request
}

// Knower says whether a work is already tracked under a provider id.
type Knower interface {
	KnownWork(ctx context.Context, provider, externalID string) (library.KnownWorkNaming, bool, error)
}

// Pipeline imports a batch through a media type's UnitType; MediaType prefixes what is logged, Logger and
// AfterPlacing are optional.
type Pipeline[P any] struct {
	Type      UnitType[P]
	MediaType string
	Logger    *slog.Logger
	// AfterPlacing is told of each work an import placed files of.
	AfterPlacing func(ctx context.Context, categoryID, workID int64)
	// Releaser takes a work back that ENSURE created for a unit nothing of which was placed; nil keeps it.
	Releaser Releaser
	// Known tells a tracked item from a new one for Request.Unknown.Hold; nil holds nothing.
	Known Knower
}

// Releaser deletes a work an import created and then placed nothing into, unless a file or a person holds it.
type Releaser interface {
	ReleaseUnplacedWork(ctx context.Context, workID int64) (bool, error)
}

// release takes back the work this unit's ENSURE created when nothing of the unit was placed; true says it is gone.
func (p Pipeline[P]) release(ctx context.Context, workID int64) bool {
	if p.Releaser == nil {
		return false
	}
	deleted, err := p.Releaser.ReleaseUnplacedWork(ctx, workID)
	if err != nil {
		p.logger().Warn(p.MediaType+" import: could not release a work nothing was placed into", slog.Int64("work_id", workID), slog.Any("error", err))
	}
	return deleted
}

// forgetReleased takes the removed work out of the unit's decision, which keeps the reading it was added from.
func forgetReleased(decision *library.UnitDecision, external model.ExternalID) {
	decision.WorkID, decision.EditionID = nil, nil
	if decision.Decision != library.UnitSkip && decision.CandidatesJSON == "" {
		decision.CandidatesJSON = library.CandidatesJSON([]model.Identification{externalCandidate(external)})
	}
}

// ImportBatch implements batch.Importer's ImportBatch: IDENTIFY, DECIDE, then PLACE of every unit decided to commit.
// A batch without a library is identified and placed nowhere.
func (p Pipeline[P]) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	identified, err := p.Type.IdentifyBatch(ctx, request)
	if err != nil {
		return batch.Result{}, err
	}
	result := batch.Result{
		Decisions:  make([]library.UnitDecision, len(request.Units)),
		Placements: make([]*library.Placement, len(request.Units)),
		Released:   make([]bool, len(request.Units)),
	}
	for index, unit := range identified.Units {
		result.Decisions[index] = unit.Decision
	}
	heldElsewhere := unitsHeldElsewhere(ctx, request, identified.Units)
	order := identified.Order
	if order == nil {
		order = make([]int, len(request.Units))
		for index := range order {
			order[index] = index
		}
	}
	for _, index := range order {
		unit := identified.Units[index]
		decision := &result.Decisions[index]
		if decision.Decision != library.UnitCommit {
			continue
		}
		if !unit.Asserted && request.NameOf(index).Disagrees(unit.WorkID, unit.External) {
			decision.Decision, decision.Reason = library.UnitQueue, batch.ReasonNameDisagrees
			continue
		}
		if request.Preview {
			decision.Decision, decision.Reason = library.UnitQueue, batch.ReasonPreview
			if _, ensures := p.Type.(Ensurer); ensures && unit.WorkID == 0 && unit.External != nil {
				decision.CandidatesJSON = library.CandidatesJSON([]model.Identification{externalCandidate(*unit.External)})
			}
			continue
		}
		if request.CategoryID == 0 {
			continue
		}
		if workID, held := heldElsewhere[index]; held {
			decision.Decision, decision.Reason, decision.WorkID = library.UnitSkip, library.UnitReasonHeldElsewhere, &workID
			continue
		}
		placing := p.routed(ctx, request, index, unit)
		if held, err := p.holdsUnknown(ctx, request, unit); held || err != nil {
			if err != nil {
				return batch.Result{}, err
			}
			decision.Decision, decision.Reason = library.UnitQueue, ReasonUnknownItem
			if decision.CandidatesJSON == "" {
				decision.CandidatesJSON = library.CandidatesJSON([]model.Identification{externalCandidate(*unit.External)})
			}
			continue
		}
		workCreated := false
		if ensurer, ensures := p.Type.(Ensurer); ensures && unit.WorkID == 0 && unit.External != nil {
			ensured, created, err := ensurer.EnsureUnit(ctx, placing, request.Units[index], *unit.External)
			if err != nil || ensured <= 0 {
				if err != nil && p.Logger != nil {
					p.Logger.Warn(p.MediaType+" not added by its id", slog.String("provider", unit.External.Provider), slog.String("id", unit.External.ExternalID), slog.Any("error", err))
				}
				decision.Decision, decision.Reason = library.UnitQueue, ReasonNotAdded
				decision.CandidatesJSON = library.CandidatesJSON([]model.Identification{externalCandidate(*unit.External)})
				continue
			}
			unit.WorkID, decision.WorkID, workCreated = ensured, &ensured, created
		}
		placed, err := p.Type.PlaceUnit(ctx, placing, request.Units[index], unit)
		if err != nil || placed == nil {
			if err != nil {
				*decision = p.unplaced(*decision, unit, request.Units[index], request.AcquisitionID != nil, err)
			}
			if workCreated && !keepsWork(err) && p.release(ctx, unit.WorkID) {
				forgetReleased(decision, *unit.External)
				result.Released[index] = true
			}
			continue
		}
		placed.WorkCreated = placed.WorkCreated || (workCreated && placed.WorkID == unit.WorkID)
		result.Placements[index] = placed
		if workID := cmp.Or(unit.WorkID, placed.WorkID); p.AfterPlacing != nil && workID != 0 {
			p.AfterPlacing(ctx, placing.CategoryID, workID)
		}
	}
	return result, nil
}

// holdsUnknown says the unit is an item nothing tracks and the import was told not to add one.
func (p Pipeline[P]) holdsUnknown(ctx context.Context, request batch.Request, unit Identified[P]) (bool, error) {
	if !request.Unknown.Hold || p.Known == nil || unit.WorkID != 0 || unit.External == nil || unit.External.Local() {
		return false, nil
	}
	_, known, err := p.Known.KnownWork(ctx, unit.External.Provider, unit.External.ExternalID)
	return !known, err
}

// unitsHeldElsewhere are the units of a download that are another work than the one it was grabbed for, which a library
// holds whole: index to work. None when any unit may be the wanted work, as in a pack.
func unitsHeldElsewhere[P any](ctx context.Context, request batch.Request, units []Identified[P]) map[int]int64 {
	if request.Target == nil || request.Target.WorkID == 0 || request.Target.Held == nil {
		return nil
	}
	held := map[int]int64{}
	for index, unit := range units {
		if unit.Decision.Decision == library.UnitSkip && unit.Decision.Reason == batch.ReasonClip {
			continue
		}
		if unit.Decision.Decision != library.UnitCommit {
			return nil
		}
		workID, complete := request.Target.Held(ctx, unit.WorkID, unit.External)
		if workID == request.Target.WorkID {
			return nil
		}
		if complete {
			held[index] = workID
		}
	}
	return held
}

// ReasonNotAdded holds a unit whose work was identified but could not be added (a provider failed, or a person removed it).
const ReasonNotAdded = "the work it is could not be added"

// ReasonUnknownItem holds a unit of an item nothing tracks yet, while adding unknown items is off.
const ReasonUnknownItem = "not in your library yet, and adding unknown items is off; choose it here to add it"

// externalCandidate is the candidate a held unit shows for a work that is identified and not yet added.
func externalCandidate(external model.ExternalID) model.Identification {
	return model.Identification{Strategy: "parse", ExternalID: &external, Precedence: model.PrecedenceSearched, Confidence: external.Confidence, Evidence: external.Evidence()}
}

// unplaced is the decision for a unit decided to commit that PLACE did not place.
func (p Pipeline[P]) unplaced(
	decision library.UnitDecision, identified Identified[P], unit inspect.Unit, downloaded bool, err error,
) library.UnitDecision {
	var refused *batch.RejectedError
	var skipped *batch.SkipError
	var held *batch.HoldError
	switch {
	case errors.Is(err, batch.ErrNothingToPlace):
		decision.Decision, decision.Reason, decision.WorkID = library.UnitSkip, batch.ReasonNothingNew, nil
	case errors.Is(err, placer.ErrBlockedContent):
		// ADR-53 part 2: a blocked hash is loud, not a unit decided but silently unplaced.
		return library.UnitDecision{UnitID: decision.UnitID, Decision: library.UnitSkip, Reason: err.Error()}
	case errors.As(err, &skipped):
		return library.UnitDecision{UnitID: decision.UnitID, Decision: library.UnitSkip, Reason: skipped.Reason}
	case errors.As(err, &held):
		decision.Decision, decision.Reason = library.UnitQueue, held.Reason
		if held.Candidates != nil {
			decision.CandidatesJSON = library.CandidatesJSON(held.Candidates)
		}
	case errors.As(err, &refused) && downloaded && refused.OnlyWorse():
		// A download that only loses to the file held has nothing to ask a person; its folder is tidied.
		return library.UnitDecision{UnitID: decision.UnitID, Decision: library.UnitSkip, Reason: library.UnitReasonWorse}
	case errors.As(err, &refused):
		// Held for a person with the rule that refused it, as the *Arrs leave such files in the download folder.
		decision.Decision, decision.Reason = library.UnitQueue, refused.Reason()
	case waits(err):
		// Decided but unplaced: the download is kept and the import retry places it once a root can take it.
		if identified.WorkID > 0 {
			return batch.WaitToPlace(decision, identified.WorkID, err)
		}
		decision.Reason, decision.WorkID = err.Error(), nil
	default:
		p.logger().Warn(p.MediaType+" import: could not place unit", slog.Int64("unit_id", decision.UnitID),
			slog.String("unit", unit.Directory), slog.Any("error", err))
		decision.Decision, decision.Reason, decision.WorkID = library.UnitFailed, err.Error(), nil
	}
	return decision
}

// keepsWork says the unit still needs the work added for it: it is placed later, or a person completes it on that work.
func keepsWork(err error) bool {
	var held *batch.HoldError
	return waits(err) || errors.As(err, &held)
}

// waits says the unit is decided and placed later, by the work it names.
func waits(err error) bool {
	return errors.Is(err, placer.ErrNoRoot) || errors.Is(err, batch.ErrWaitToPlace)
}

func (p Pipeline[P]) logger() *slog.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return slog.Default()
}
