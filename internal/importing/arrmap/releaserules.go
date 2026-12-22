package arrmap

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/arrimport"
)

// ReleaseRules are one *Arr's release profiles, custom formats and the scores its quality profiles give the formats.
type ReleaseRules struct {
	Profiles []arrimport.ReleaseProfile
	Formats  []arrimport.CustomFormat
	Scores   []arrimport.ScoredProfile
}

// Unconverted is one of the *Arr's rules the release filters cannot express, by its name there.
type Unconverted struct{ Name, Reason string }

// Why a rule is left out.
const (
	UnconvertedIndexer      = "indexer"
	UnconvertedConditions   = "conditions"
	UnconvertedNegated      = "negated"
	UnconvertedNotTitle     = "not_title"
	UnconvertedPattern      = "pattern"
	UnconvertedMinimumScore = "minimum_score"
)

// ReleaseRuleSource is what an *Arr client answers about its release rules.
type ReleaseRuleSource interface {
	ReleaseProfiles(ctx context.Context) ([]arrimport.ReleaseProfile, error)
	CustomFormats(ctx context.Context) ([]arrimport.CustomFormat, error)
	ScoredProfiles(ctx context.Context) ([]arrimport.ScoredProfile, error)
}

// ReadReleaseRules reads what the instance will tell; an app version without one of the three just has none of it.
func ReadReleaseRules(ctx context.Context, source ReleaseRuleSource, logger *slog.Logger) ReleaseRules {
	var rules ReleaseRules
	var err error
	warn := func(what string) {
		if err != nil && logger != nil {
			logger.Warn("arr import: "+what+" not read", "error", err)
		}
	}
	rules.Profiles, err = source.ReleaseProfiles(ctx)
	warn("release profiles")
	rules.Formats, err = source.CustomFormats(ctx)
	warn("custom formats")
	if len(rules.Formats) > 0 {
		rules.Scores, err = source.ScoredProfiles(ctx)
		warn("quality profiles")
	}
	return rules
}

// Of are the filters that apply to an item with these tags and this quality profile: the words of every release
// profile without tags or sharing one, and the profile's scored custom formats. A term between slashes is a pattern.
func (r ReleaseRules) Of(tags []int64, qualityProfileID int64) []library.ReleaseFilter {
	var filters []library.ReleaseFilter
	for _, profile := range r.Profiles {
		if !profile.Enabled || profile.IndexerID != 0 ||
			(len(profile.Tags) > 0 && !slices.ContainsFunc(profile.Tags, func(tag int64) bool { return slices.Contains(tags, tag) })) {
			continue
		}
		add := func(kind, term string, points int64) {
			if value, regex, ok := releaseTerm(term); ok {
				filters = append(filters, library.ReleaseFilter{Kind: kind, Value: value, IsRegex: regex, Score: points})
			}
		}
		for _, term := range profile.Required {
			add("must_contain", term, 0)
		}
		for _, term := range profile.Ignored {
			add("must_not_contain", term, 0)
		}
		for _, term := range profile.Preferred {
			add("prefer", term.Key, term.Value)
		}
	}
	return append(filters, r.scoredFormats(qualityProfileID)...)
}

// scoredFormats are a quality profile's custom formats as filters: a scored one is a preferred pattern, and one whose
// score no other format could lift back to the profile's minimum is a denied one.
func (r ReleaseRules) scoredFormats(qualityProfileID int64) []library.ReleaseFilter {
	var filters []library.ReleaseFilter
	for _, profile := range r.Scores {
		if profile.ID != qualityProfileID {
			continue
		}
		var gains int64
		for _, item := range profile.FormatItems {
			gains += max(item.Score, 0)
		}
		for _, item := range profile.FormatItems {
			index := slices.IndexFunc(r.Formats, func(format arrimport.CustomFormat) bool { return format.ID == item.Format })
			if index < 0 || item.Score == 0 {
				continue
			}
			expression, reason := titleExpression(r.Formats[index])
			switch {
			case reason != "":
			case item.Score < 0 && item.Score+gains < profile.MinFormatScore:
				filters = append(filters, library.ReleaseFilter{Kind: "must_not_contain", Value: expression, IsRegex: true})
			default:
				filters = append(filters, library.ReleaseFilter{Kind: "prefer", Value: expression, IsRegex: true, Score: item.Score})
			}
		}
	}
	return filters
}

// Unconverted lists the enabled release profiles, scored custom formats and score minimums that do not carry over.
func (r ReleaseRules) Unconverted() []Unconverted {
	var left []Unconverted
	for _, profile := range r.Profiles {
		name := profile.Name
		terms := slices.Concat(profile.Required, profile.Ignored)
		for _, term := range profile.Preferred {
			terms = append(terms, term.Key)
		}
		if name == "" {
			name = strings.Join(terms, ", ")
		}
		switch {
		case !profile.Enabled:
		case profile.IndexerID != 0:
			left = append(left, Unconverted{Name: name, Reason: UnconvertedIndexer})
		default:
			for _, term := range terms {
				if _, _, ok := releaseTerm(term); !ok && strings.TrimSpace(term) != "" {
					left = append(left, Unconverted{Name: term, Reason: UnconvertedPattern})
				}
			}
		}
	}
	scored := map[int64]bool{}
	for _, profile := range r.Scores {
		for _, item := range profile.FormatItems {
			scored[item.Format] = scored[item.Format] || item.Score != 0
		}
		if profile.MinFormatScore > 0 {
			left = append(left, Unconverted{Name: profile.Name, Reason: UnconvertedMinimumScore})
		}
	}
	for _, format := range r.Formats {
		if _, reason := titleExpression(format); reason != "" && scored[format.ID] {
			left = append(left, Unconverted{Name: format.Name, Reason: reason})
		}
	}
	return left
}

// releaseTerm reads one word or /pattern/ of a release profile; not ok for an empty one or a pattern that cannot run here.
func releaseTerm(term string) (value string, regex, ok bool) {
	term = strings.TrimSpace(term)
	if len(term) > 2 && strings.HasPrefix(term, "/") && strings.HasSuffix(term, "/") {
		term = term[1 : len(term)-1]
		return term, true, runs(term)
	}
	return term, false, term != ""
}

// runs says whether a .NET pattern is one this engine can match, which a lookaround is not.
func runs(pattern string) bool {
	_, err := regexp.Compile("(?i)" + pattern)
	return err == nil
}

// titleExpression is the one release-title pattern a custom format amounts to, or why it is not one.
func titleExpression(format arrimport.CustomFormat) (expression, reason string) {
	switch {
	case len(format.Specifications) != 1:
		return "", UnconvertedConditions
	case format.Specifications[0].Implementation != "ReleaseTitleSpecification":
		return "", UnconvertedNotTitle
	case format.Specifications[0].Negate:
		return "", UnconvertedNegated
	}
	for _, field := range format.Specifications[0].Fields {
		if text, ok := field.Value.(string); ok && field.Name == "value" && runs(text) && text != "" {
			return text, ""
		}
	}
	return "", UnconvertedPattern
}
