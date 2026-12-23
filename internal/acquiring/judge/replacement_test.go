package judge_test

import (
	"encoding/json"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
)

func qualityOf(rank int, label string) model.Decision {
	return model.Decision{Quality: model.QualityVector{Tiers: []model.TierValue{{Dimension: "lossless", Rank: rank, Label: label}}}}
}

func TestReplacement_NamesTheTierThatDecided(t *testing.T) {
	won := judge.Replacement{ItemID: 5, ArrivedID: 11, IncumbentID: 10, Arrived: qualityOf(0, "lossless"), Incumbent: qualityOf(1, "lossy"), Won: true}.Decision()
	if won.Outcome != library.ImportDecisionImport || won.IncumbentObject != 10 || won.DesiredItemID != 5 {
		t.Errorf("won = %+v, want an IMPORT of item 5 over object 10", won)
	}
	var reason judge.Reason
	if err := json.Unmarshal([]byte(won.Reason), &reason); err != nil || reason != (judge.Reason{DecidedBy: "lossless", Winner: "arrived"}) {
		t.Errorf("reason = %+v, %v; want lossless decided for the arrival", reason, err)
	}
	var comparison judge.Comparison
	if err := json.Unmarshal([]byte(won.Comparison), &comparison); err != nil || comparison.Arrived.MediaObjectID != 11 || comparison.Incumbent.Tiers[0].Label != "lossy" {
		t.Errorf("comparison = %+v, %v; want both sides with their tiers", comparison, err)
	}
}

func TestReplacement_ATieKeepsTheIncumbent(t *testing.T) {
	tied := judge.Replacement{ItemID: 5, ArrivedID: 11, IncumbentID: 10, Arrived: qualityOf(0, "lossless"), Incumbent: qualityOf(0, "lossless")}.Decision()
	if tied.Outcome != library.ImportDecisionRejectWorse {
		t.Errorf("outcome = %q, want REJECT_WORSE: a tie keeps the owned file", tied.Outcome)
	}
	var reason judge.Reason
	if err := json.Unmarshal([]byte(tied.Reason), &reason); err != nil || reason != (judge.Reason{DecidedBy: "score", Winner: "incumbent"}) {
		t.Errorf("reason = %+v, %v; want the score, incumbent kept", reason, err)
	}
}

// A bitrate only slightly nearer the target decides nothing, so the record names neither it nor the arrival as winner.
func TestReplacement_ARefusalNeverNamesTheArrivalAsWinner(t *testing.T) {
	near := func(rank int) model.Decision {
		return model.Decision{Quality: model.QualityVector{Tiers: []model.TierValue{{Dimension: "audio_bitrate_distance", Rank: rank}}}}
	}
	refused := judge.Replacement{Arrived: near(100_000), Incumbent: near(200_000)}.Decision()
	var reason judge.Reason
	if err := json.Unmarshal([]byte(refused.Reason), &reason); err != nil || refused.Outcome != library.ImportDecisionRejectWorse || reason != (judge.Reason{DecidedBy: "score", Winner: "incumbent"}) {
		t.Errorf("decision = %s %+v, %v; want a refusal the incumbent won", refused.Outcome, reason, err)
	}
}
