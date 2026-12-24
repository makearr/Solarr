package importjob

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// reasonMoved marks a held unit a person sent to another library.
const reasonMoved = "moved to another library"

// OtherTypeReading is the refusal to confirm a unit whose best reading is another media type's: the way on is to move it
// to a library of that type. It is a kind of ErrNoCandidate, for callers that only ask whether anything could be placed.
type OtherTypeReading struct{ MediaType, Title string }

func (r OtherTypeReading) Error() string {
	return fmt.Sprintf("importjob: the best reading is another media type (%s %q)", r.MediaType, r.Title)
}

// Is makes the refusal match ErrNoCandidate.
func (r OtherTypeReading) Is(target error) bool { return target == ErrNoCandidate }

// MoveUnit sends a held unit to another library and reads it there as that library's type does, for a person to confirm
// or name; nothing is placed.
func (m ManualCommitter) MoveUnit(ctx context.Context, unitID, categoryID int64) error {
	unit, err := m.sessions.GetUnit(ctx, unitID)
	if err != nil {
		return fmt.Errorf("importjob: get unit %d: %w", unitID, err)
	}
	if unit.Decision != library.UnitQueue {
		return fmt.Errorf("importjob: unit %d: %w", unitID, ErrUnitNotQueued)
	}
	session, err := m.sessions.Get(ctx, unit.SessionID)
	if err != nil {
		return fmt.Errorf("importjob: get session %d: %w", unit.SessionID, err)
	}
	if err := checkPlaceable(session); err != nil {
		return err
	}
	importer := m.importerFor(categoryID)
	if _, ok := importer.(importbatch.HeldCommitter); !ok {
		return fmt.Errorf("importjob: unit %d: %w", unitID, ErrHeldCommitNotBuilt)
	}
	walked, err := m.rewalk(ctx, session, unit, importer)
	if err != nil {
		return err
	}
	root, own := unitsRoot(m.fsys, session.SourcePath)
	matches := importer.MatchUnits(ctx, importbatch.MatchRequestOf(importbatch.Request{
		CategoryID: categoryID, AcquisitionID: session.AcquisitionID, SourcePath: root, Loose: own != nil,
		Units: []inspect.Unit{walked}, Threshold: secondOpinionFloor(0),
	}, false))
	var match importbatch.UnitMatch
	if len(matches) == 1 {
		match = matches[0]
	}
	encoded, err := json.Marshal(movedCandidates(match))
	if err != nil {
		return fmt.Errorf("importjob: encode candidates for unit %d: %w", unitID, err)
	}
	// Files left out of a placing stay that wherever they are read, so they are never placed in bulk.
	reason := reasonMoved
	if unit.Reason == library.UnitReasonUnpaired {
		reason = unit.Reason
	}
	if err := m.sessions.SetUnitCategory(ctx, unitID, categoryID); err != nil {
		return err
	}
	if err := m.sessions.SetUnitDecisions(ctx, session.ID, []library.UnitDecision{{
		UnitID: unitID, Decision: library.UnitQueue, Confidence: match.Confidence, CandidatesJSON: string(encoded), Reason: reason,
	}}); err != nil {
		return fmt.Errorf("importjob: record the move of unit %d: %w", unitID, err)
	}
	return nil
}

// movedCandidates lists what the other type read with its own answer first, which "Commit anyway" takes.
func movedCandidates(match importbatch.UnitMatch) []model.Identification {
	out := slices.Clone(match.Candidates)
	switch {
	case match.WorkID > 0:
		// The same form a resolved unit that waits to be placed is kept in.
		return append([]model.Identification{{
			Strategy: importbatch.StrategyResolved, WorkID: &match.WorkID, Precedence: model.PrecedenceAsserted, Confidence: 1,
		}}, out...)
	case match.External != nil:
		same := func(c model.Identification) bool {
			return c.ExternalID != nil && c.ExternalID.Provider == match.External.Provider && c.ExternalID.ExternalID == match.External.ExternalID
		}
		if at := slices.IndexFunc(out, same); at >= 0 {
			first := out[at]
			return append([]model.Identification{first}, slices.Delete(out, at, at+1)...)
		}
		external := *match.External
		return append([]model.Identification{{
			Strategy: importbatch.StrategyResolved, ExternalID: &external, Precedence: model.PrecedenceSearched, Confidence: match.Confidence,
		}}, out...)
	}
	return out
}
