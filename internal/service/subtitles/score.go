package subtitles

import (
	"path"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
)

// Points each component of a score is worth; they add up to 100, a hash match outranking any release likeness, which
// outranks what the provider says the subtitle belongs to.
const (
	pointsHash       = 40
	pointsGroup      = 20
	pointsSource     = 12
	pointsResolution = 8
	pointsTitle      = 10
	pointsNumbering  = 10
)

// Target is the video and the one subtitle wanted for it.
type Target struct {
	// FileName is the video's own name, the best evidence of the release a subtitle must fit.
	FileName string
	Title    string
	Year     int
	// Season and Episode are set for an episode.
	Season, Episode int
	Language        string
	Forced          bool
	// HearingImpaired is the library's rule: "ignore", "only" or "any".
	HearingImpaired string
}

// Component is one part of a score.
type Component struct {
	Name   string
	Points int
}

// Rejection says why a candidate may not be used at all; empty means it may.
type Rejection string

// The reasons a candidate is refused before it is scored.
const (
	RejectLanguage        Rejection = "language"
	RejectForced          Rejection = "forced"
	RejectHearingImpaired Rejection = "hearing_impaired"
	RejectTitle           Rejection = "title"
	RejectNumbering       Rejection = "numbering"
	RejectBlocked         Rejection = "blocked"
)

// Decision is how well a candidate fits a target.
type Decision struct {
	Rejected   Rejection
	Components []Component
	Score      int
}

// Score rates a candidate against a target. Hard gates come first (language, forced, hearing impaired, and what the
// provider says it belongs to), then the additive components.
func Score(target Target, candidate subtitleprovider.Candidate) Decision {
	switch {
	case !strings.EqualFold(candidate.Language, target.Language):
		return Decision{Rejected: RejectLanguage}
	case candidate.Forced != target.Forced:
		return Decision{Rejected: RejectForced}
	case target.HearingImpaired == "ignore" && candidate.HearingImpaired, target.HearingImpaired == "only" && !candidate.HearingImpaired:
		return Decision{Rejected: RejectHearingImpaired}
	}
	titleFits := true
	if candidate.FeatureTitle != "" && target.Title != "" {
		wanted, said := squash(target.Title), squash(candidate.FeatureTitle)
		titleFits = strings.Contains(wanted, said) || strings.Contains(said, wanted)
	}
	if !titleFits {
		return Decision{Rejected: RejectTitle}
	}
	numberingFits := true
	switch {
	case target.Season > 0 || target.Episode > 0:
		if candidate.Season > 0 || candidate.Episode > 0 {
			numberingFits = candidate.Season == target.Season && candidate.Episode == target.Episode
		}
	case candidate.FeatureYear > 0 && target.Year > 0:
		numberingFits = candidate.FeatureYear == target.Year
	}
	if !numberingFits {
		return Decision{Rejected: RejectNumbering}
	}

	var decision Decision
	add := func(name string, points int) {
		decision.Components = append(decision.Components, Component{Name: name, Points: points})
		decision.Score += points
	}
	if candidate.HashMatch {
		add("hash", pointsHash)
	}
	file, release := parsetv.ParseClaims(target.FileName), parsetv.ParseClaims(candidate.Release)
	if group := parsetv.ParseReleaseGroup(target.FileName); group != "" && strings.EqualFold(group, parsetv.ParseReleaseGroup(candidate.Release)) {
		add("release_group", pointsGroup)
	}
	if file.Source != "" && file.Source == release.Source {
		add("source", pointsSource)
	}
	if file.Resolution != 0 && file.Resolution == release.Resolution {
		add("resolution", pointsResolution)
	}
	add("title", pointsTitle)
	add("numbering", pointsNumbering)
	return decision
}

// squash is a title as titles are compared: lower case letters and digits only.
func squash(title string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// stem is a file name without its extension.
func stem(name string) string { return strings.TrimSuffix(path.Base(name), path.Ext(name)) }
