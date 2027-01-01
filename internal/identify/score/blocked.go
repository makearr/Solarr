package score

import (
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/model"
)

// refusedByLists is what of the block lists' entries the profile does not take; the profile wins over the lists.
func refusedByLists(profile Profile, facts Facts) []model.Rejection {
	var refused []model.Rejection
	for _, block := range facts.Release.Blocked {
		if accepts(profile, facts, block) {
			continue
		}
		name := block.Name
		switch {
		case name != "":
		case block.Match == matchPattern:
			name = block.Text
		default:
			name = block.Value
		}
		refused = append(refused, model.Rejection{Rule: model.RuleBlocked, Field: block.Category, Wanted: block.List, Got: name})
	}
	return refused
}

// The matches a profile answers by something else than its Accept list.
const (
	matchSource  = "source"
	matchGroup   = "group"
	matchPattern = "pattern"
)

// accepts says the profile takes the entry: named under "also accept", a source it ranks, or a group it scores up.
func accepts(profile Profile, facts Facts, block model.Block) bool {
	if slices.ContainsFunc(profile.Require.Accept, func(accepted string) bool {
		return strings.EqualFold(accepted, block.Category) || strings.EqualFold(accepted, block.Value) ||
			block.Name != "" && strings.EqualFold(accepted, block.Name)
	}) {
		return true
	}
	switch block.Match {
	case matchSource:
		_, ranked := rankInGroups(profile.Tiers["source"], block.Value)
		return ranked
	case matchGroup:
		return slices.ContainsFunc(profile.Scoring, func(rule ScoringRule) bool {
			return rule.Score > 0 && slices.ContainsFunc(rule.Specs, func(spec Spec) bool { return spec.Field == "release_group" && !spec.Negate }) &&
				scoringRuleMatches(rule, facts, nil)
		})
	}
	return false
}
