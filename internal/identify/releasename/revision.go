package releasename

import (
	"regexp"
	"strconv"
	"strings"
)

// Revision is what a name says of being a corrected release.
type Revision struct {
	Proper, Repack, Rerip bool
	// Real counts the REAL tags.
	Real int
	// Version is an explicit number ("v2", "REPACK2"), zero when none is written.
	Version int
}

// Number is the revision as one count: 1 for a first release, one more than an explicit number that a PROPER or
// REPACK stands beside.
func (r Revision) Number() int {
	switch {
	case (r.Proper || r.Repack || r.Rerip) && r.Version > 0:
		return r.Version + 1
	case r.Proper || r.Repack || r.Rerip:
		return 2
	case r.Version > 0:
		return r.Version
	}
	return 1
}

// Tokens says how a kind of name writes a version number.
type Tokens int

// The token styles: video writes "v2" after a number or in brackets, audio only glued to a digit (a lone "V2" is an
// encoder preset), print as a word of its own.
const (
	VideoTokens Tokens = iota
	AudioTokens
	PrintTokens
)

var (
	properRe = regexp.MustCompile(`(?i)\bproper\b`)
	repackRe = regexp.MustCompile(`(?i)\brepack\d?\b`)
	reripRe  = regexp.MustCompile(`(?i)\brerip\d?\b`)
	realRe   = regexp.MustCompile(`\bREAL\b`)
	versions = map[Tokens]*regexp.Regexp{
		VideoTokens: regexp.MustCompile(`(?i)\d[-._ ]?v(\d)[-._ ]|\[v(\d)\]|repack(\d)|rerip(\d)|(?:480|576|720|1080|2160)p[._ ]v(\d)`),
		AudioTokens: regexp.MustCompile(`(?i)\dv(\d)[-._ ]|\[v(\d)\]|repack(\d)|rerip(\d)`),
		PrintTokens: regexp.MustCompile(`(?i)\bv([2-9])\b`),
	}
)

// ReadRevision reads the revision a name states.
func ReadRevision(name string, tokens Tokens) Revision {
	spaced := strings.ReplaceAll(name, "_", " ")
	revision := Revision{
		Proper: properRe.MatchString(spaced), Repack: repackRe.MatchString(spaced), Rerip: reripRe.MatchString(spaced),
		Real: len(realRe.FindAllString(name, -1)),
	}
	for _, match := range versions[tokens].FindAllStringSubmatchIndex(spaced, -1) {
		// "MP3 v2" names a preset.
		if match[0] >= 2 && strings.EqualFold(spaced[match[0]-2:match[0]], "mp") {
			continue
		}
		for group := 1; group < len(match)/2; group++ {
			if match[2*group] >= 0 {
				revision.Version, _ = strconv.Atoi(spaced[match[2*group]:match[2*group+1]])
				return revision
			}
		}
	}
	return revision
}
