package batch

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// EvidenceLearned marks a candidate a person's earlier correction named or ruled out.
const EvidenceLearned = "learned"

// What a person said of this very name, and of the same name with another episode or quality: both are statements, so
// they clear the commit threshold.
const (
	learnedName    = 0.99
	learnedPattern = 0.95
)

// preference weighs a source a library prefers: it reorders readings of near equal confidence.
var preference = match.Weight{Agree: 1, Disagree: 1}

// Learner is what corrections taught.
type Learner interface {
	Lookup(ctx context.Context, categoryID int64, keys []string) ([]learned.Rule, error)
	Applied(ctx context.Context, at time.Time, ids []int64) error
}

// Recall applies a library's learned rules to what a matcher read. The zero value changes nothing.
type Recall struct {
	Rules  Learner
	Clock  clock.Clock
	Logger *slog.Logger
}

// Apply is found, the match of one unit, as what corrections say of the unit's names changes it.
func (r Recall) Apply(ctx context.Context, request MatchRequest, unit inspect.Unit, found UnitMatch) UnitMatch {
	if r.Rules == nil || found.WorkID < 0 || len(unit.Media) == 0 {
		return found
	}
	relPaths := make([]string, len(unit.Media))
	for index, file := range unit.Media {
		relPaths[index] = file.RelPath
	}
	// A scan's source is the library's own root, whose name says nothing of a unit.
	var dirs []string
	if !request.InPlace {
		dirs = append(dirs, request.FolderName())
	}
	names := map[learned.Kind]map[string]bool{learned.KindName: {}, learned.KindPattern: {}}
	var keys []string
	add := func(kind learned.Kind, key string) {
		if key != "" && !names[kind][key] {
			names[kind][key] = true
			keys = append(keys, key)
		}
	}
	for _, name := range learned.UnitNames(relPaths, dirs...) {
		key := learned.NameKey(name)
		source, parts := learned.Stems(key)
		add(learned.KindName, key)
		add(learned.KindPattern, source)
		add(learned.KindPattern, parts)
	}
	rules, err := r.Rules.Lookup(ctx, request.CategoryID, keys)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("learned rules unreadable", slog.Any("error", err))
		}
		return found
	}
	rules = slices.DeleteFunc(rules, func(rule learned.Rule) bool {
		return rule.Kind != learned.KindProvider && !names[rule.Kind][rule.Key]
	})
	found, used := applyRules(rules, found)
	// The names stage of an import asks before the files are read; only the answer that places counts.
	if len(used) > 0 && !request.NamesOnly {
		if err := r.Rules.Applied(ctx, r.Clock.Now(), used); err != nil && r.Logger != nil {
			r.Logger.Warn("learned rules not counted", slog.Any("error", err))
		}
	}
	return found
}

// applyRules is found under the rules that bear on it, and the ids of those that changed something.
func applyRules(rules []learned.Rule, found UnitMatch) (UnitMatch, []int64) {
	var used []int64
	said, ok := strongest(rules, found.Candidates)
	found.Candidates = slices.Clone(found.Candidates)
	for _, rule := range rules {
		if !rule.Refuses || ok && said.Targets(rule.Provider, rule.ExternalID, rule.WorkID) {
			continue
		}
		hit := false
		for index, candidate := range found.Candidates {
			if targets(rule, candidate) {
				found.Candidates[index] = weigh(candidate, match.Signal{Kind: match.KindLearned, Source: match.SourceLearned, Reliability: 1, Contradiction: true})
				hit = true
			}
		}
		external := found.External
		if found.WorkID > 0 && rule.WorkID == found.WorkID || external != nil && rule.Targets(external.Provider, external.ExternalID, 0) {
			found.WorkID, found.External, found.ClearLead, found.Files, hit = 0, nil, false, nil, true
		}
		if hit {
			found.Confidence = BestConfidence(found.Candidates)
			used = append(used, rule.ID)
		}
	}
	if ok {
		return placeAs(said, found), append(used, said.ID)
	}
	preferred := false
	for _, rule := range rules {
		if rule.Kind != learned.KindProvider {
			continue
		}
		for index, candidate := range found.Candidates {
			if candidate.ExternalID != nil && candidate.ExternalID.Provider == rule.Key {
				found.Candidates[index] = weigh(candidate, match.Signal{Kind: match.KindLearned, Source: match.SourceLearned, Agreement: 1, Reliability: 0.5})
				preferred = true
				used = append(used, rule.ID)
				break
			}
		}
	}
	if preferred {
		found.Candidates = model.MergeIdentifications(found.Candidates)
		if found.WorkID == 0 && found.External == nil {
			found.Confidence = BestConfidence(found.Candidates)
		}
	}
	return found, used
}

// strongest is the rule that says what the unit is: a name over a pattern, the library's own over a wider one, else the newest.
func strongest(rules []learned.Rule, candidates []model.Identification) (learned.Rule, bool) {
	rank := func(rule learned.Rule) int {
		rank := 0
		if rule.Kind == learned.KindName {
			rank += 2
		}
		if rule.CategoryID != nil {
			rank++
		}
		return rank
	}
	var best learned.Rule
	found := false
	for _, rule := range rules {
		if rule.Refuses || rule.Kind == learned.KindProvider || rule.Kind == learned.KindPattern && outweighed(rule, candidates) {
			continue
		}
		if !found || rank(rule) > rank(best) || rank(rule) == rank(best) && rule.ID > best.ID {
			best, found = rule, true
		}
	}
	return best, found
}

// outweighed says a shared name must not decide: its target carries a hard contradiction, or the file states another work.
func outweighed(rule learned.Rule, candidates []model.Identification) bool {
	return slices.ContainsFunc(candidates, func(candidate model.Identification) bool {
		if targets(rule, candidate) {
			return candidate.Fit != nil && candidate.Fit.Contradiction != ""
		}
		return candidate.Precedence == model.PrecedenceAsserted
	})
}

func targets(rule learned.Rule, candidate model.Identification) bool {
	var provider, externalID string
	var workID int64
	if candidate.ExternalID != nil {
		provider, externalID = candidate.ExternalID.Provider, candidate.ExternalID.ExternalID
	}
	if candidate.WorkID != nil {
		workID = *candidate.WorkID
	}
	return rule.Targets(provider, externalID, workID)
}

// weigh adds one signal to a candidate's confidence through the shared aggregator, its own confidence as the prior.
func weigh(candidate model.Identification, signal match.Signal) model.Identification {
	prior := min(max(candidate.Confidence, 0.001), 0.999)
	verdict := match.Combine(match.Profile{
		Bias: math.Log(prior / (1 - prior)), Weights: map[match.Kind]match.Weight{match.KindLearned: preference},
	}, []match.Signal{signal})
	candidate.Confidence = verdict.Confidence
	fit := model.Fit{}
	if candidate.Fit != nil {
		fit = *candidate.Fit
	}
	fit.Shares = append(slices.Clone(fit.Shares), verdict.Shares...)
	if signal.Contradiction {
		fit.Contradiction = string(signal.Kind)
	}
	candidate.Fit = &fit
	candidate.Evidence = append(slices.Clone(candidate.Evidence), model.MatchEvidence{Kind: EvidenceLearned, Detail: "a correction"})
	return candidate
}

// placeAs is the unit as the work a rule names, its candidate first.
func placeAs(rule learned.Rule, found UnitMatch) UnitMatch {
	confidence := learnedPattern
	if rule.Kind == learned.KindName {
		confidence = learnedName
	}
	same := found.WorkID > 0 && found.WorkID == rule.WorkID ||
		found.External != nil && rule.Targets(found.External.Provider, found.External.ExternalID, 0)
	said := model.Identification{
		Strategy: EvidenceLearned, Precedence: model.PrecedenceAsserted, Confidence: confidence,
		Evidence: []model.MatchEvidence{{Kind: EvidenceLearned, Detail: rule.Shown}},
		Fit: &model.Fit{Score: confidence, Title: rule.Title, Shares: []model.SignalShare{{
			Kind: string(match.KindLearned), Source: string(match.SourceLearned), Agreement: 1, Reliability: 1,
		}}},
	}
	if rule.ExternalID != "" {
		said.ExternalID = &model.ExternalID{Provider: rule.Provider, ExternalID: rule.ExternalID, Confidence: confidence, Title: rule.Title}
	}
	if rule.WorkID != 0 {
		workID := rule.WorkID
		said.WorkID = &workID
	}
	found.Candidates = append([]model.Identification{said}, slices.DeleteFunc(found.Candidates, func(candidate model.Identification) bool {
		return targets(rule, candidate)
	})...)
	found.Confidence, found.ClearLead, found.Title = confidence, false, rule.Title
	if same {
		return found
	}
	found.Files = nil
	if rule.WorkID != 0 {
		found.WorkID, found.External = rule.WorkID, nil
		return found
	}
	found.WorkID, found.External = 0, said.ExternalID
	return found
}

// Chain is Apply for a type that decides over an identifier chain: the pick is the learned work, or none where what was
// picked is ruled out. changed says the chain's own placing of the files no longer holds.
func (r Recall) Chain(ctx context.Context, request MatchRequest, unit inspect.Unit, result model.ChainResult) (model.ChainResult, bool) {
	before := UnitMatch{Candidates: result.Candidates, Confidence: BestConfidence(result.Candidates)}
	if result.Best != nil {
		before.External = result.Best.ExternalID
	}
	after := r.Apply(ctx, request, unit, before)
	changed := (after.External == nil) != (before.External == nil) ||
		after.External != nil && (after.External.Provider != before.External.Provider || after.External.ExternalID != before.External.ExternalID)
	result.Candidates = after.Candidates
	switch {
	case !changed && result.Best != nil:
		// The merged pick may have moved in the list.
		if index := slices.IndexFunc(after.Candidates, func(c model.Identification) bool {
			return c.ExternalID != nil && c.ExternalID.Provider == before.External.Provider && c.ExternalID.ExternalID == before.External.ExternalID
		}); index >= 0 {
			result.Best = &result.Candidates[index]
		}
	case changed && after.External != nil:
		result.Best = &result.Candidates[0]
	case changed:
		result.Best = nil
	}
	return result, changed
}
