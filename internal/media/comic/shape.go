package comic

import (
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/parsecomic"
)

// A source may list single issues and collected books as two series of one name; a file's shape tells which it is from.
const (
	shapeIssues    = "issues"
	shapeCollected = "collected"
)

var (
	collectedSeries = regexp.MustCompile(`(?i)collect|trade[ _]?paperback|omnibus|graphic[ _]novel`)
	issueSeries     = regexp.MustCompile(`(?i)ongoing|limited[ _]series|mini[ _-]?series|saddle`)
	collectedWord   = regexp.MustCompile(`(?i)\b(?:collected|tpb|trade paperback|omnibus)\b`)
)

// shapeOf reads a source's publishing format and binding; "" where they say neither.
func shapeOf(format, binding string) string {
	said := format + " | " + binding
	switch {
	case collectedSeries.MatchString(said):
		return shapeCollected
	case issueSeries.MatchString(said):
		return shapeIssues
	}
	return ""
}

// claimedShape is what a file's names say it is: a collected book by its word, else an issue by its number, else the
// book a lone volume number counts.
func claimedShape(claims []parsecomic.Claim) string {
	switch {
	case slices.ContainsFunc(claims, func(c parsecomic.Claim) bool {
		return c.Format == "tpb" || c.Format == "hc" || c.Format == "gn" || c.Format == "omnibus" || collectedWord.MatchString(c.Group)
	}):
		return shapeCollected
	case slices.ContainsFunc(claims, func(c parsecomic.Claim) bool { return strings.TrimSpace(c.IssueNumber) != "" }):
		return shapeIssues
	case slices.ContainsFunc(claims, func(c parsecomic.Claim) bool { return c.Volume > 0 && c.Volume < 1900 && c.Chapter == "" }):
		return shapeCollected
	}
	return ""
}

// byShape narrows series of one title to those of the file's shape, or of none stated; never to nothing.
func byShape(found []Candidate, ev Evidence) []Candidate {
	kept := slices.DeleteFunc(slices.Clone(found), func(c Candidate) bool { return ev.Shape != "" && c.Shape != "" && c.Shape != ev.Shape })
	if len(kept) == 0 {
		return found
	}
	return kept
}
