package judge

import (
	"context"
	"errors"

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
	rules, err := LibraryProfiles(ctx, desired, snapshot, itemID, categoryID)
	if errors.Is(err, ErrNoQualityProfile) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rules = ForUpgrade(rules)
	language, err := LanguagePolicyFor(ctx, desired, snapshot, categoryID, itemID)
	if err != nil {
		return nil, err
	}
	arrivedDecision, ownedDecision := EvaluateInOrder(rules, arrived, language), EvaluateInOrder(rules, owned, language)
	if UpgradeBeats(rules, arrivedDecision, ownedDecision, owned.File, MinScoreGain(rules, owned.File)) {
		return nil, nil
	}
	refused := Replacement{
		ItemID: itemID, IncumbentID: ownedObjectID, Arrived: arrivedDecision, Incumbent: ownedDecision,
		ArrivedFacts: arrived, IncumbentFacts: owned, Rules: rules,
	}
	if err := desired.RecordImportDecision(ctx, refused.Decision()); err != nil {
		return nil, err
	}
	return &model.Rejection{Rule: RuleNotAnUpgrade, Field: "quality", Wanted: "strictly better than the owned file", Got: "no better"}, nil
}
