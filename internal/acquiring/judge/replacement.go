package judge

import (
	"encoding/json"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
)

// ReplacementSide is one file in a replacement: where it ranks on each tier and its score.
type ReplacementSide struct {
	MediaObjectID int64             `json:"media_object_id"`
	Tiers         []model.TierValue `json:"tiers"`
	Score         float64           `json:"score"`
}

// Comparison is the side-by-side of two files for one part: what came in against what was owned.
type Comparison struct {
	Arrived   ReplacementSide `json:"arrived"`
	Incumbent ReplacementSide `json:"incumbent"`
}

// Reason says which tier decided, or that the tiers tied and the score did; a tie keeps the incumbent (ADR-40).
type Reason struct {
	DecidedBy string `json:"decided_by"`
	Winner    string `json:"winner"`
}

func side(id int64, decision model.Decision) ReplacementSide {
	return ReplacementSide{MediaObjectID: id, Tiers: decision.Quality.Tiers, Score: decision.Score()}
}

// Replacement is one settled part: the downloaded file that arrived and the owned one it was judged against.
type Replacement struct {
	ItemID                       int64
	ArrivedID, IncumbentID       int64
	Arrived, Incumbent           model.Decision
	ArrivedFacts, IncumbentFacts score.Facts
	// Rules are the profiles both were judged by.
	Rules []RankedProfile
	// Won is what was done about it: the arrival replaces the incumbent.
	Won bool
}

// Decision is the import decision the store dates: IMPORT when the arrival won, REJECT_WORSE when it did not, and the
// tier that told the two apart.
func (r Replacement) Decision() library.ImportDecision {
	comparison := Comparison{Arrived: side(r.ArrivedID, r.Arrived), Incumbent: side(r.IncumbentID, r.Incumbent)}
	reason, outcome := Reason{DecidedBy: "score", Winner: "incumbent"}, library.ImportDecisionRejectWorse
	if _, tier := decidingTier(r.Rules, r.Arrived, r.Incumbent, r.IncumbentFacts.File); tier >= 0 {
		reason.DecidedBy = r.Arrived.Quality.Tiers[tier].Dimension
	}
	if r.Won {
		reason.Winner, outcome = "arrived", library.ImportDecisionImport
	}
	probe, _ := json.Marshal(r.ArrivedFacts.File)
	compared, _ := json.Marshal(comparison)
	why, _ := json.Marshal(reason)
	return library.ImportDecision{
		DesiredItemID: r.ItemID, IncumbentObject: r.IncumbentID, ArrivedProbe: string(probe), Comparison: string(compared),
		Outcome: outcome, Reason: string(why),
	}
}
