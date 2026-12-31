package titlekey

import (
	"regexp"
	"slices"
)

// partMarkers find the number that tells the parts of a series or of a split recording apart.
var partMarkers = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:book|volume|vol)[ ._]*0*(\d+)\b`),
	regexp.MustCompile(`(?i)\b(?:part|pt)[ ._]*0*(\d+)\b`),
	regexp.MustCompile(`(?i)\b(?:chapter|episode)[ ._]*0*(\d+)\b`),
	regexp.MustCompile(`(?i)\b0*(\d+)[ ._]of[ ._]\d+\b`),
}

// OtherPart says a name and a title number a part differently: the second book is not the third.
func OtherPart(name, title string) bool {
	return slices.ContainsFunc(partMarkers, func(marker *regexp.Regexp) bool {
		named, wanted := marker.FindStringSubmatch(name), marker.FindStringSubmatch(title)
		return named != nil && wanted != nil && named[1] != wanted[1]
	})
}
