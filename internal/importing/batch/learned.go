package batch

import (
	"context"
	"log/slog"
	"maps"
	"math"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
)

// The evidence of a candidate a person's earlier correction named or ruled out, and of one its neighbours support.
const (
	EvidenceLearned = "learned"
	EvidenceRelated = "related"
)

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

// Relatives says which candidates have something in common with works recognised beside them.
type Relatives interface {
	Kin(ctx context.Context, candidates []model.Identification, others []int64) ([]learned.Tie, error)
}

// Recall applies a library's learned rules and relations to what a matcher read. The zero value changes nothing.
type Recall struct {
	Rules     Learner
	Relatives Relatives
	Clock     clock.Clock
	Logger    *slog.Logger
}

// Apply is found, the match of one unit, as what corrections say of the unit's names changes it.
func (r Recall) Apply(ctx context.Context, request MatchRequest, unit inspect.Unit, found UnitMatch) UnitMatch {
	if r.Rules == nil || found.WorkID < 0 || len(unit.Media) == 0 {
		return found
	}
	rules := r.Matching(ctx, request, unit)
	found, used := applyRules(rules, found)
	// The names stage of an import asks before the files are read; only the answer that places counts.
	if len(used) > 0 && !request.NamesOnly {
		r.Count(ctx, used...)
		if len(found.Candidates) > 0 && found.Candidates[0].Strategy == EvidenceLearned {
			NoteCorrected(ctx, unit, found.Candidates[0])
		}
	}
	return found
}

// Count notes that rules changed an answer.
func (r Recall) Count(ctx context.Context, ids ...int64) {
	if err := r.Rules.Applied(ctx, r.Clock.Now(), ids); err != nil && r.Logger != nil {
		r.Logger.Warn("learned rules not counted", slog.Any("error", err))
	}
}

// RuleRefused turns away a file a person took off the work before.
const RuleRefused = "refused_by_correction"

// Unrefused is a unit an import places on the work without the files a person took off it, and why each was left.
func (r Recall) Unrefused(ctx context.Context, categoryID int64, unit inspect.Unit, workID int64) (inspect.Unit, []model.Rejection) {
	var refused []model.Rejection
	kept := make([]inspect.File, 0, len(unit.Media))
	for _, file := range unit.Media {
		if r.RefusesFile(ctx, MatchRequest{CategoryID: categoryID}, file.RelPath, workID) {
			refused = append(refused, model.Rejection{Rule: RuleRefused, Field: "file", Got: path.Base(file.RelPath)})
			continue
		}
		kept = append(kept, file)
	}
	if refused != nil {
		unit.Media = kept
	}
	return unit, refused
}

// Matching is the active rules that bear on one unit's names.
func (r Recall) Matching(ctx context.Context, request MatchRequest, unit inspect.Unit) []learned.Rule {
	if r.Rules == nil || len(unit.Media) == 0 {
		return nil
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
		return nil
	}
	// A name corrected with its year speaks for other releases of it too, as a pattern: never to refuse one.
	for index, rule := range rules {
		if rule.Kind == learned.KindName && !rule.Refuses && !names[learned.KindName][rule.Key] && names[learned.KindPattern][rule.Key] && learned.Dated(rule.Key) {
			rules[index].Kind = learned.KindPattern
		}
	}
	rules = slices.DeleteFunc(rules, func(rule learned.Rule) bool {
		if rule.Kind != learned.KindProvider {
			return !names[rule.Kind][rule.Key]
		}
		// A preference learned from one naming convention says nothing of names of another.
		return rule.Shown != "" && rule.Shown != rule.Key && !slices.ContainsFunc(keys, func(key string) bool {
			return learned.Convention(key) == rule.Shown
		})
	})
	return rules
}

// RefusesFile says a person took exactly this file name off the work: a unit of many files is refused file by file.
func (r Recall) RefusesFile(ctx context.Context, request MatchRequest, relPath string, workID int64) bool {
	if r.Rules == nil || workID <= 0 {
		return false
	}
	key := learned.NameKey(path.Base(relPath))
	if key == "" {
		return false
	}
	rules, err := r.Rules.Lookup(ctx, request.CategoryID, []string{key})
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("learned rules unreadable", slog.Any("error", err))
		}
		return false
	}
	index := slices.IndexFunc(rules, func(rule learned.Rule) bool {
		return rule.Refuses && rule.Kind == learned.KindName && rule.Key == key && rule.WorkID == workID
	})
	if index < 0 {
		return false
	}
	r.Count(ctx, rules[index].ID)
	return true
}

// Numbered is how a person placed a file of this numbering key in the series, nil when they never did.
func (r Recall) Numbered(ctx context.Context, categoryID int64, key string, workID int64) *learned.Rule {
	if r.Rules == nil || key == "" || workID <= 0 {
		return nil
	}
	rules, err := r.Rules.Lookup(ctx, categoryID, []string{key})
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("learned rules unreadable", slog.Any("error", err))
		}
		return nil
	}
	index := slices.IndexFunc(rules, func(rule learned.Rule) bool {
		return rule.Kind == learned.KindNumbering && rule.Key == key && rule.WorkID == workID
	})
	if index < 0 {
		return nil
	}
	return &rules[index]
}

// Said is the rule that says what a unit of these rules is, for a type that places file by file.
func Said(rules []learned.Rule) (learned.Rule, bool) { return strongest(rules, nil) }

// SaidConfidence is what a correction is worth: the exact name more than a shared stem.
func SaidConfidence(rule learned.Rule) float64 {
	if rule.Kind == learned.KindName {
		return learnedName
	}
	return learnedPattern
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
		if rule.Refuses || rule.Kind != learned.KindName && rule.Kind != learned.KindPattern || rule.Kind == learned.KindPattern && outweighed(rule, candidates) {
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

// weigh adds signals to a candidate's confidence through the shared aggregator, its own confidence as the prior.
func weigh(candidate model.Identification, signals ...match.Signal) model.Identification {
	prior := min(max(candidate.Confidence, 0.001), 0.999)
	verdict := match.Combine(match.Profile{
		Bias:    math.Log(prior / (1 - prior)),
		Weights: map[match.Kind]match.Weight{match.KindLearned: preference, match.KindRelation: relationWeight, match.KindSiblings: siblingWeight},
	}, signals)
	candidate.Confidence = verdict.Confidence
	fit := model.Fit{}
	if candidate.Fit != nil {
		fit = *candidate.Fit
	}
	fit.Shares = append(slices.Clone(fit.Shares), verdict.Shares...)
	evidence := model.MatchEvidence{Kind: EvidenceRelated, Detail: "what lies beside it"}
	if verdict.Contradiction != "" {
		fit.Contradiction = string(verdict.Contradiction)
	}
	if signals[0].Kind == match.KindLearned {
		evidence = model.MatchEvidence{Kind: EvidenceLearned, Detail: "a correction"}
	}
	candidate.Fit = &fit
	candidate.Evidence = append(slices.Clone(candidate.Evidence), evidence)
	return candidate
}

// placeAs is the unit as the work a rule names, its candidate first.
func placeAs(rule learned.Rule, found UnitMatch) UnitMatch {
	confidence := SaidConfidence(rule)
	same := found.WorkID > 0 && found.WorkID == rule.WorkID ||
		found.External != nil && rule.Targets(found.External.Provider, found.External.ExternalID, 0)
	said := model.Identification{
		Strategy: EvidenceLearned, Precedence: model.PrecedenceAsserted, Confidence: confidence,
		Evidence: []model.MatchEvidence{{Kind: EvidenceLearned, Detail: rule.Shown}},
		Fit: &model.Fit{Score: confidence, Title: rule.Title, Shares: []model.SignalShare{{
			Kind: string(match.KindLearned), Source: string(match.SourceLearned), Agreement: 1, Reliability: 1,
		}}},
	}
	// A held unit shows the title it goes to from this, as one a search read does.
	if rule.Title != "" {
		said.Evidence = append(said.Evidence, model.MatchEvidence{Kind: "parse", Detail: rule.Title})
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

// What kinship with a neighbour is worth: it tips a near tie, and alone places nothing that was far from the threshold.
var (
	relationWeight = match.Weight{Agree: 1}
	siblingWeight  = match.Weight{Agree: 0.6}
)

// Settle places a held unit whose candidate is kin to what was recognised in the same folder or the one above, when
// that lifts it over floor and clear of the others. Only units placed on their own evidence count, so one wrong guess
// does not pull the rest along.
func (r Recall) Settle(ctx context.Context, request MatchRequest, matches []UnitMatch, floor float64) []UnitMatch {
	if r.Relatives == nil || len(matches) < 2 {
		return matches
	}
	beside := map[string][]neighbour{}
	for index, found := range matches {
		if found.WorkID > 0 && found.Confidence >= floor && index < len(request.Units) {
			for _, folder := range Neighbourhoods(request.Units[index]) {
				beside[folder] = append(beside[folder], neighbour{work: found.WorkID, kind: unitKind(request.Units[index])})
			}
		}
	}
	for index, found := range matches {
		if found.WorkID != 0 || found.External != nil || !unplaced(found.Files) || len(found.Candidates) == 0 || index >= len(request.Units) {
			continue
		}
		var near []neighbour
		var others []int64
		for _, folder := range Neighbourhoods(request.Units[index]) {
			for _, one := range beside[folder] {
				near, others = append(near, one), append(others, one.work)
			}
		}
		if len(others) == 0 {
			continue
		}
		ties, err := r.Relatives.Kin(ctx, found.Candidates, others)
		if err != nil {
			if r.Logger != nil {
				r.Logger.Warn("relations unreadable", slog.Any("error", err))
			}
			continue
		}
		// The same work beside it is kin when this is another part of it, or another format of it, not a second copy.
		held := unitKind(request.Units[index])
		for at, tie := range ties {
			if tie.Work != 0 && slices.ContainsFunc(near, func(one neighbour) bool { return one.work == tie.Work && (tie.Parted || one.kind != held) }) {
				ties[at].Related = true
			}
		}
		matches[index] = r.placeFiles(ctx, request, Beside(found, ties, floor))
	}
	return matches
}

type neighbour struct {
	work int64
	kind filekind.Kind
}

func unitKind(unit inspect.Unit) filekind.Kind {
	if len(unit.Media) == 0 {
		return filekind.Other
	}
	return filekind.Of(unit.Media[0].RelPath)
}

// unplaced says no file of a unit answered per file is on any work yet.
func unplaced(files map[string]FileMatch) bool {
	for _, file := range files {
		if !file.Unplaced || file.Work != nil {
			return false
		}
	}
	return true
}

// placeFiles lets the files of a unit just placed take the parts already read for them.
func (r Recall) placeFiles(ctx context.Context, request MatchRequest, match UnitMatch) UnitMatch {
	if match.WorkID == 0 && match.External == nil {
		return match
	}
	files := maps.Clone(match.Files)
	for relPath, file := range files {
		if r.RefusesFile(ctx, request, relPath, match.WorkID) {
			file.Parts = nil
		}
		file.Unplaced = len(file.Parts) == 0
		files[relPath] = file
	}
	match.Files = files
	return match
}

// Neighbourhoods are the folder a unit lies in and the one above it, never the source's own root.
func Neighbourhoods(unit inspect.Unit) []string {
	if len(unit.Media) == 0 {
		return nil
	}
	var folders []string
	for folder := path.Dir(unit.Media[0].RelPath); folder != "." && folder != "/" && len(folders) < 2; folder = path.Dir(folder) {
		folders = append(folders, folder)
	}
	return folders
}

// Beside weighs each candidate by what it shares with its neighbours, ties in candidate order, and places the unit when
// that puts one over floor and clear of the others.
func Beside(found UnitMatch, ties []learned.Tie, floor float64) UnitMatch {
	candidates := slices.Clone(found.Candidates)
	boosted := false
	for index, candidate := range candidates {
		if index >= len(ties) || candidate.Fit != nil && candidate.Fit.Contradiction != "" {
			continue
		}
		var signals []match.Signal
		if ties[index].Related {
			signals = append(signals, match.Signal{Kind: match.KindRelation, Source: match.SourceLibrary, Agreement: 1, Reliability: 1})
		}
		if ties[index].Maker {
			signals = append(signals, match.Signal{Kind: match.KindSiblings, Source: match.SourceFolder, Agreement: 1, Reliability: 1})
		}
		if len(signals) > 0 {
			candidates[index], boosted = weigh(candidate, signals...), true
		}
	}
	if !boosted {
		return found
	}
	candidates = model.MergeIdentifications(candidates)
	found.Candidates = candidates
	best := candidates[0]
	found.Confidence = best.Confidence
	ahead := len(candidates) == 1 || best.Precedence > candidates[1].Precedence || best.Confidence > candidates[1].Confidence
	if !ahead || best.Confidence < floor {
		return found
	}
	switch {
	case best.WorkID != nil:
		found.WorkID = *best.WorkID
	case best.ExternalID != nil && !best.ExternalID.Local():
		external := *best.ExternalID
		external.Confidence = best.Confidence
		found.External = &external
	}
	return found
}
