package batch

import (
	"context"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// Readings answers what the other media types read in a unit of a library; none where no other type could take it.
type Readings func(ctx context.Context, categoryID int64, sourcePath string, unit inspect.Unit) []model.Identification

// WeighOtherTypes pools each unsettled or clear-lead unit of a library scan with the other types' readings. A scan never
// places a file as another type: a unit whose own candidate does not lead the pool waits in Review with both.
func WeighOtherTypes(ctx context.Context, readings Readings, on bool, request MatchRequest, matches []UnitMatch) []UnitMatch {
	if readings == nil {
		return matches
	}
	for i := range matches {
		match := matches[i]
		held := match.WorkID == 0 && match.External == nil && len(match.Candidates) > 0 && !retries(match)
		if i >= len(request.Units) || !held && !match.ClearLead {
			continue
		}
		rivals := readings(ctx, request.CategoryID, request.SourcePath, request.Units[i])
		if len(rivals) == 0 {
			continue
		}
		rule := model.LeadRule{On: on, Rivals: rivals}
		switch {
		case held:
			match = match.Lead(rule)
			if !match.ClearLead {
				match.Candidates, match.Rivals = model.RankReadings(match.Candidates, rivals), rivals
			} else {
				match.Rivals = rivals
			}
		default:
			if _, ahead := rule.Pick(match.Candidates); ahead {
				match.Candidates = append(match.Candidates[:1:1], model.RankReadings(match.Candidates[1:], rivals)...)
				match.Rivals = rivals
			} else {
				match = UnitMatch{Candidates: model.RankReadings(match.Candidates, rivals), Rivals: rivals}
				match.Confidence = BestConfidence(match.Candidates)
			}
		}
		matches[i] = match
	}
	return matches
}

func retries(match UnitMatch) bool {
	for _, file := range match.Files {
		if file.Retry {
			return true
		}
	}
	return false
}
