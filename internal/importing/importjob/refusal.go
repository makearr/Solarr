package importjob

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/moving/mover"
)

// The kinds of refusal a bulk placing records, which the Review queue words.
const (
	refusalNothingNew  = "nothing_new"
	refusalTaken       = "taken"
	refusalOtherType   = "other_type"
	refusalNoCandidate = "no_candidate"
	refusalWeakGuess   = "weak_guess"
	refusalBlocked     = "blocked"
	refusalNoRoot      = "no_root"
	refusalChanged     = "changed"
	refusalRules       = "rules"
	refusalFailed      = "failed"
)

// refusedReason is a unit's reason after it could not be placed: "REFUSED|kind|detail".
func refusedReason(err error) string {
	var taken *mover.DestinationTaken
	var other OtherTypeReading
	var rejected *importbatch.RejectedError
	kind, detail := refusalFailed, err.Error()
	switch {
	case errors.As(err, &taken):
		kind, detail = refusalTaken, taken.Path
	case errors.As(err, &other):
		kind, detail = refusalOtherType, other.Title
	case errors.As(err, &rejected):
		kind, detail = refusalRules, strings.TrimPrefix(rejected.Reason(), importbatch.RefusedRulesPrefix)
	case errors.Is(err, importbatch.ErrNothingToPlace):
		kind, detail = refusalNothingNew, ""
	case errors.Is(err, ErrNoCandidate), errors.Is(err, importbatch.ErrUnresolved):
		kind, detail = refusalNoCandidate, ""
	case errors.Is(err, importbatch.ErrGuessTooWeak):
		kind, detail = refusalWeakGuess, ""
	case errors.Is(err, placer.ErrBlockedContent):
		kind, detail = refusalBlocked, ""
	case errors.Is(err, placer.ErrNoRoot), errors.Is(err, importbatch.ErrWaitToPlace):
		kind, detail = refusalNoRoot, ""
	case errors.Is(err, ErrUnitChanged):
		kind, detail = refusalChanged, ""
	}
	return fmt.Sprintf("REFUSED|%s|%s", kind, detail)
}

// noteRefusal keeps on a unit why a bulk placing could not take it. A unit waiting for a metadata source keeps that
// reason, which matches it again by itself.
func (m ManualCommitter) noteRefusal(ctx context.Context, unit library.Unit, placeErr error) error {
	if _, _, silent := library.ParseSilentReason(unit.Reason); silent {
		return nil
	}
	decision := library.UnitDecision{
		UnitID: unit.ID, Decision: unit.Decision, Confidence: unit.Confidence, CandidatesJSON: unit.CandidatesJSON,
		WorkID: unit.WorkID, EditionID: unit.EditionID, Reason: refusedReason(placeErr),
	}
	if err := m.sessions.SetUnitDecisions(ctx, unit.SessionID, []library.UnitDecision{decision}); err != nil {
		return fmt.Errorf("importjob: record why unit %d was not placed: %w", unit.ID, err)
	}
	return nil
}
