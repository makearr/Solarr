package judge

import (
	"context"
	"errors"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
)

// RuleNotAnUpgrade is the rejection of an arrived file that does not win.
const RuleNotAnUpgrade = model.RuleNotAnUpgrade

// RefuseWorse judges a file about to be placed over an owned one with the library's upgrade rules, before anything is
// placed: nil when it strictly wins (a tie keeps the owned file) or no profile judges, else the structured rejection;
// the refusal is recorded as a REJECT_WORSE decision for the item.
func RefuseWorse(
	ctx context.Context, desired library.Desired, snapshot *settings.Snapshot, itemID, categoryID, ownedObjectID int64, arrived, owned score.Facts,
) (*model.Rejection, error) {
	if model.KeepsOwned(ctx) {
		return &model.Rejection{Rule: RuleNotAnUpgrade, Field: "source", Wanted: "a missing file", Got: "one is owned here"}, nil
	}
	contest, err := ContestFor(ctx, desired, snapshot, itemID, categoryID)
	if errors.Is(err, ErrNoQualityProfile) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if contest.Beats(arrived, owned) {
		return nil, nil
	}
	if err := desired.RecordImportDecision(ctx, contest.Settled(itemID, 0, ownedObjectID, arrived, owned, false)); err != nil {
		return nil, err
	}
	// A release that is not what its name says is shown with both values.
	if at := slices.IndexFunc(arrived.Release.Contradicted, score.Contradiction.Disproves); at >= 0 {
		claim := arrived.Release.Contradicted[at]
		return &model.Rejection{Rule: RuleNotAnUpgrade, Field: claim.Field, Wanted: claim.Claimed + ", as named", Got: claim.Measured + " measured"}, nil
	}
	return &model.Rejection{Rule: RuleNotAnUpgrade, Field: "quality", Wanted: "strictly better than the owned file", Got: "no better"}, nil
}
