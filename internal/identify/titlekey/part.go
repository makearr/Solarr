package titlekey

import (
	"regexp"
	"slices"
	"strings"
)

// partMarkers find the number that tells the parts of a series or of a split recording apart.
var partMarkers = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:book|volume|vol)[ ._]*0*(\d+)\b`),
	regexp.MustCompile(`(?i)\b(?:part|pt)[ ._]*0*(\d+)\b`),
	regexp.MustCompile(`(?i)\b(?:chapter|episode)[ ._]*0*(\d+)\b`),
	regexp.MustCompile(`(?i)\b0*(\d+)[ ._]of[ ._]\d+\b`),
}

// laterPart is a second or later part number and the words before it.
var laterPart = regexp.MustCompile(`(?i)^(.*?)\b(?:part|pt|vol|volume|chapter)[ ._]*0*([2-9]|[1-9]\d+)\b`)

// LaterPart says name writes title and then numbers a later part of it, which the unnumbered title is not.
func LaterPart(name, title string) bool {
	found := laterPart.FindStringSubmatch(name)
	return found != nil && Fold(title, Compact) != "" && strings.HasSuffix(Fold(found[1], Compact), Fold(title, Compact))
}

// OtherPart says a name and a title number a part differently: the second book is not the third.
func OtherPart(name, title string) bool {
	return slices.ContainsFunc(partMarkers, func(marker *regexp.Regexp) bool {
		named, wanted := marker.FindStringSubmatch(name), marker.FindStringSubmatch(title)
		return named != nil && wanted != nil && named[1] != wanted[1]
	})
}
