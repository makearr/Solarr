package subtitles

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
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
	// A subtitle of another cut runs out of step, so it loses more than its release likeness earns.
	pointsOtherCut = -30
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
	// Policy is what the video's quality profile keeps.
	Policy subtitlefile.Policy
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
	case target.Policy.HearingImpaired == subtitlefile.Drop && candidate.HearingImpaired:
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
	file, release := parsetv.ParseClaims(target.FileName), parsetv.ParseClaims(candidate.Release)
	fileSource, releaseSource := sourceFamily(file.Source), sourceFamily(release.Source)
	// Providers hold hashes a wrong upload brought along; a stated source that contradicts the file gives it away.
	if candidate.HashMatch && (fileSource == "" || releaseSource == "" || fileSource == releaseSource) {
		add("hash", pointsHash)
	}
	if sameGroup(parsetv.ParseReleaseGroup(target.FileName), parsetv.ParseReleaseGroup(candidate.Release)) {
		add("release_group", pointsGroup)
	}
	if fileSource != "" && fileSource == releaseSource {
		add("source", pointsSource)
	}
	if file.Resolution != 0 && file.Resolution == release.Resolution {
		add("resolution", pointsResolution)
	}
	add("title", pointsTitle)
	add("numbering", pointsNumbering)
	if candidate.Release != "" && cut(target.FileName) != cut(candidate.Release) {
		add("cut", pointsOtherCut)
	}
	return decision
}

// sourceFamily is the master a source was made from: subtitles timed for one fit its siblings.
func sourceFamily(source string) string {
	switch source {
	case "webdl", "webrip":
		return "web"
	case "bluray", "bdrip", "brrip":
		return "bluray"
	case "dvd", "dvdr":
		return "dvd"
	case "hdtv", "pdtv", "dsr", "sdtv", "tvrip":
		return "broadcast"
	}
	return source
}

// sisterGroups release the same masters under several names.
var sisterGroups = [][]string{{"framestor", "w4nk3r", "bhdstudio"}, {"lol", "dimension"}, {"asap", "immerse", "fleet"}, {"avs", "sva"}}

func sameGroup(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(a, b) || slices.ContainsFunc(sisterGroups, func(group []string) bool {
		return slices.Contains(group, strings.ToLower(a)) && slices.Contains(group, strings.ToLower(b))
	})
}

var cutRe = regexp.MustCompile(`(?i)\b(extended|unrated|uncut|theatrical|director'?s[ ._-]?cut|final[ ._-]?cut)\b`)

// cut is the edition a name states, "" for none; the theatrical cut is what an unmarked name holds.
func cut(name string) string {
	stated := squash(cutRe.FindString(name))
	if stated == "theatrical" {
		return ""
	}
	return stated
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
