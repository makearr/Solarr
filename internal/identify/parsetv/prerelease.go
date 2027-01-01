package parsetv

import (
	"regexp"
	"strings"

	"github.com/dlclark/regexp2"
)

var (
	// discRe is from Radarr's BRDISKRegex (ATTRIBUTION), narrowed: only a disc word makes a whole disc, never a codec.
	discRe    = compile(`^(?!.*\b((?<!HD[._ -]|HD)DVD|BDRip|720p|MKV|XviD|WMV|d3g|(BD)?REMUX|^(?=.*1080p)(?=.*HEVC)|[xh][-_. ]?26[456]|German.*[DM]L|((?<=\d{4}).*German.*([DM]L)?)(?=.*\b(AVC|HEVC|VC[-_. ]?1|MVC|MPEG[-_. ]?2)\b))\b)(((?=.*\b(Blu[-_. ]?ray|BD)\b)((?=.*\b(BDMV|ISO|UNTOUCHED)\b)|(?=.*\b(?:19|20)\d{2}\b.*\bMenus?\b)))|^((?=.*\b(((?=.*\b((.*_)?COMPLETE.*|Dis[ck])\b)(?=.*(Blu[-_. ]?ray|HD[-_. ]?DVD)))|3D[-_. ]?BD|BR[-_. ]?DISK|Full[-_. ]?Blu[-_. ]?ray|^((?=.*((BD|UHD)[-_. ]?(25|50|66|100|ISO)))))))).*`, regexp2.IgnoreCase)
	dvdDiscRe = regexp.MustCompile(`(?i)\b(?:\d?x?M?DVD-?[R59])\b`)
	// A title starts no name with these, and none is a word of one.
	plainPrereleaseRe = regexp.MustCompile(`(?i)[. _\[(-](?:(?P<cam>HD-?CAM(?:-?Rip)?|CAM-?Rip|HQ-?CAM|NEW-?CAM)|(?P<telesync>HD-?TS(?:-?Rip)?|TS-?Rip|TELESYNCH?)|(?P<telecine>HD-?TC|TELECINE)|(?P<screener>DVD-?SCR(?:EENER)?))(?:$|[. _\])-])`)
	// These are also words of titles, so they count only behind the year or the resolution.
	wordPrereleaseRe = regexp.MustCompile(`(?i)[. _\[(-](?:(?P<cam>CAM)|(?P<telesync>PDVD)|(?P<telecine>TC)|(?P<workprint>WORKPRINT|WP)|(?P<screener>SCR|SCREENER)|(?P<regional>R[56]|REGIONAL))(?:$|[. _\])-])`)
	wordTelesyncRe   = regexp.MustCompile(`(?i)[. _\[(-]TS[. _\])-]`)
	anchorRe         = regexp.MustCompile(`(?i)[. _\[(-](?:(?:19|20)\d{2}|(?:480|576|720|1080|2160)[pi])(?:$|[. _\])-])`)
)

// parsePrerelease reads a source no profile takes by default, "" when the name states none.
func parsePrerelease(normalized string) string {
	if isMatch(discRe, normalized) {
		return "brdisk"
	}
	if found := namedGroup(plainPrereleaseRe, normalized); found != "" {
		return found
	}
	if anchor := anchorRe.FindStringIndex(normalized); anchor != nil {
		// The separator closing the anchor is the one the word needs in front of it.
		rest := normalized[anchor[1]-1:]
		// A final "-TS" is the release group.
		if dash := strings.LastIndexByte(rest, '-'); dash > 0 && !strings.ContainsAny(rest[dash:], ". _") {
			rest = rest[:dash]
		}
		// A final ".ts" is a file's extension, so this word needs something behind it.
		if wordTelesyncRe.MatchString(rest) {
			return "telesync"
		}
		if found := namedGroup(wordPrereleaseRe, rest); found != "" {
			return found
		}
	}
	if dvdDiscRe.MatchString(normalized) {
		return "dvdr"
	}
	return ""
}

func namedGroup(re *regexp.Regexp, text string) string {
	m := re.FindStringSubmatch(text)
	for i, name := range re.SubexpNames() {
		if name != "" && m != nil && m[i] != "" {
			return name
		}
	}
	return ""
}
