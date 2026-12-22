package batch

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// Readings answers what the other media types read in a unit of a library; none where no other type could take it.
type Readings func(ctx context.Context, categoryID int64, sourcePath string, unit inspect.Unit) []model.Identification

// WeighOtherTypes pools each unsettled or clear-lead unit of a library scan with the other types' readings. A scan never
// places a file as another type: a unit whose own candidate does not lead the pool waits in Review with both. A type that
// answers per file (music) has the readings listed beside each held file's candidates, and nothing placed by them.
func WeighOtherTypes(ctx context.Context, readings Readings, on bool, request MatchRequest, matches []UnitMatch) []UnitMatch {
	if readings == nil {
		return matches
	}
	for i := range matches {
		match := matches[i]
		held := match.WorkID == 0 && match.External == nil && !retries(match)
		perFile := len(match.Files) > 0 && len(match.Candidates) == 0
		if i >= len(request.Units) || !held && !match.ClearLead || perFile && !holdsOnly(match) {
			continue
		}
		rivals := readings(ctx, request.CategoryID, request.SourcePath, request.Units[i])
		if len(rivals) == 0 {
			continue
		}
		rule := model.LeadRule{On: on, Rivals: rivals}
		switch {
		case perFile:
			match.Files, match.Rivals = besideHeld(match.Files, rivals), rivals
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

// holdsOnly says no file of the unit was placed and at least one waits; an unverified work's file still waits.
func holdsOnly(match UnitMatch) bool {
	waits := false
	for _, file := range match.Files {
		if file.Work != nil && !file.Work.External.Local() || file.Work == nil && !file.Unplaced && !file.Ignored {
			return false
		}
		waits = waits || file.Unplaced
	}
	return waits
}

// besideHeld lists the readings with each held file's own candidates, by fit where both sides are on the shared scale,
// else after them: a confidence of another scale is never compared.
func besideHeld(files map[string]FileMatch, rivals []model.Identification) map[string]FileMatch {
	out := make(map[string]FileMatch, len(files))
	for path, file := range files {
		if file.Unplaced {
			if slices.ContainsFunc(file.Candidates, func(c model.Identification) bool { return c.Fit == nil }) {
				file.Candidates = append(slices.Clip(file.Candidates), rivals...)
			} else {
				file.Candidates = model.RankReadings(file.Candidates, rivals)
			}
		}
		out[path] = file
	}
	return out
}

func retries(match UnitMatch) bool {
	for _, file := range match.Files {
		if file.Retry {
			return true
		}
	}
	return false
}
