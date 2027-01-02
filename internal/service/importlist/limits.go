package importlist

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/language"
)

// LimitName is one of a list's limits, as preview and settings name it.
type LimitName string

// The limits; each is stored among a list's options as "limit_<name>".
const (
	LimitMinVotes   LimitName = "min_votes"
	LimitMinRating  LimitName = "min_rating"
	LimitMinRuntime LimitName = "min_runtime"
	LimitMaxRuntime LimitName = "max_runtime"
	LimitMaxAge     LimitName = "max_age"
	LimitLanguages  LimitName = "languages"
)

const limitPrefix = "limit_"

var limitNames = []LimitName{LimitMinVotes, LimitMinRating, LimitMinRuntime, LimitMaxRuntime, LimitMaxAge, LimitLanguages}

// Limits are what a list refuses to add; a zero or nil field limits nothing.
type Limits struct {
	MinVotes, MinRuntime, MaxRuntime int64
	MinRating                        float64
	// MaxAge is a pointer because age 0 is a limit.
	MaxAge    *int64
	Languages []string
}

// Any says whether anything is limited, and so whether an entry must be described.
func (l Limits) Any() bool { return len(l.names()) > 0 }

// names are the limits that are set.
func (l Limits) names() []LimitName {
	set := []bool{l.MinVotes > 0, l.MinRating > 0, l.MinRuntime > 0, l.MaxRuntime > 0, l.MaxAge != nil, len(l.Languages) > 0}
	var names []LimitName
	for i, name := range limitNames {
		if set[i] {
			names = append(names, name)
		}
	}
	return names
}

// LimitHit is a limit an entry broke, with the entry's own value.
type LimitHit struct {
	Limit LimitName
	Value string
}

// splitLimits takes the limits out of a list's options and answers the type's own settings beside them.
func splitLimits(options Options) (own Options, limits Limits, problems config.Problems) {
	own = Options{}
	for key, value := range options {
		name, isLimit := strings.CutPrefix(key, limitPrefix)
		if !isLimit || !slices.Contains(limitNames, LimitName(name)) {
			own[key] = value
			continue
		}
		if value = strings.TrimSpace(value); value == "" {
			continue
		}
		if !limits.set(LimitName(name), value) {
			problems = append(problems, config.Problem{Path: "options." + key, Value: value, Expectation: expectations[LimitName(name)]})
		}
	}
	if limits.MaxRuntime > 0 && limits.MinRuntime > limits.MaxRuntime {
		problems = append(problems, config.Problem{Path: "options." + limitPrefix + string(LimitMaxRuntime), Value: strconv.FormatInt(limits.MaxRuntime, 10), Expectation: "at least the shortest runtime"})
	}
	return own, limits, problems
}

var expectations = map[LimitName]string{
	LimitMinVotes: "a number of votes", LimitMinRating: "a rating from 0 to 10", LimitMinRuntime: "a number of minutes",
	LimitMaxRuntime: "a number of minutes", LimitMaxAge: "an age in years", LimitLanguages: "language codes or names, separated by commas",
}

func (l *Limits) set(name LimitName, value string) bool {
	number, err := strconv.ParseInt(value, 10, 64)
	whole := err == nil && number >= 0
	switch name {
	case LimitMinVotes:
		l.MinVotes = number
	case LimitMinRuntime:
		l.MinRuntime = number
	case LimitMaxRuntime:
		l.MaxRuntime = number
	case LimitMaxAge:
		l.MaxAge = &number
	case LimitMinRating:
		rating, err := strconv.ParseFloat(value, 64)
		l.MinRating = rating
		return err == nil && !math.IsNaN(rating) && rating >= 0 && rating <= 10
	case LimitLanguages:
		for _, one := range strings.Split(value, ",") {
			if one = strings.TrimSpace(one); one == "" {
				continue
			}
			code := language.Code(one)
			if code == "" {
				return false
			}
			l.Languages = append(l.Languages, code)
		}
		return true
	}
	return whole
}

// judge answers the limits a title's description breaks, and those it states nothing to judge by, which let it pass.
func (l Limits) judge(preview media.WorkPreview, ageOf func(string) (int64, bool)) (held []LimitHit, unknown []LimitName) {
	facts := map[string]string{}
	for _, fact := range preview.Facts {
		facts[fact.Key] = fact.Value
	}
	var rating media.PreviewRating
	for _, one := range preview.Ratings {
		if one.Votes > rating.Votes || (rating.Score == 0 && one.Votes == rating.Votes) {
			rating = one
		}
	}
	check := func(name LimitName, limited, known, broken bool, value string) {
		switch {
		case !limited:
		case !known:
			unknown = append(unknown, name)
		case broken:
			held = append(held, LimitHit{Limit: name, Value: value})
		}
	}
	check(LimitMinVotes, l.MinVotes > 0, rating.Votes > 0, rating.Votes < l.MinVotes, strconv.FormatInt(rating.Votes, 10))
	check(LimitMinRating, l.MinRating > 0, rating.Score > 0, rating.Score < l.MinRating, strconv.FormatFloat(rating.Score, 'f', 1, 64))
	runtime, err := strconv.ParseInt(facts[media.FactRuntimeMin], 10, 64)
	known := err == nil && runtime > 0
	check(LimitMinRuntime, l.MinRuntime > 0, known, runtime < l.MinRuntime, facts[media.FactRuntimeMin])
	check(LimitMaxRuntime, l.MaxRuntime > 0, known, runtime > l.MaxRuntime, facts[media.FactRuntimeMin])
	if l.MaxAge != nil {
		certification := facts[media.FactCertification]
		age, known := int64(0), false
		if ageOf != nil {
			age, known = ageOf(certification)
		}
		check(LimitMaxAge, true, known, age > *l.MaxAge, certification)
	}
	spoken := language.Code(facts[media.FactLanguage])
	check(LimitLanguages, len(l.Languages) > 0, spoken != "", !slices.Contains(l.Languages, spoken), spoken)
	return held, unknown
}
