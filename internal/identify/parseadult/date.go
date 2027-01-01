package parseadult

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	// A date stands alone: no digit on either side.
	isoDate     = regexp.MustCompile(`(?:^|\D)((?:19|20)\d{2})[-_. ]([01]\d)[-_. ]([0-3]\d)(?:\D|$)`)
	dayDate     = regexp.MustCompile(`(?:^|\D)([0-3]\d)[-_./ ]([0-3]\d)[-_./ ]((?:19|20)\d{2})(?:\D|$)`)
	writtenDate = regexp.MustCompile(`(?i)\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)(?:uary|ruary|ch|il|e|y|ust|t|tember|ober|ember)?\.? ([0-3]?\d)(?:st|nd|rd|th)?,? ((?:19|20)\d{2})\b`)
	// shortDate is a two-digit year, read only straight behind the studio's tag.
	shortDate  = regexp.MustCompile(`^\s*\[[^\]]+\]\s*(\d{2})[. ](\d{2})[. ](\d{2})(?:\D|$)`)
	leadingTag = regexp.MustCompile(`^\s*(?:\[([^\]]*)\]|\(([^)]*)\))[\s._-]*`)
	leadingWeb = regexp.MustCompile(`(?i)^\s*(?:www\.)?[a-z0-9-]+\.(?:org|to|net|se|cc)\s+-\s+`)
	bracketTag = regexp.MustCompile(`\[[^\]]*\]`)
	// noiseTag is a leading tag that names no studio.
	noiseTag = regexp.MustCompile(`(?i)^(?:u?hd|fhd|4k|vr|request|req|www\..*|.*\.(?:org|to|net))$`)
)

var monthNumbers = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}

// maxStudioWords is how long a studio written with no separator behind it can be; more is a title.
const maxStudioWords = 4

// findDate is the first release date a name writes, as yyyy-mm-dd, and the span it takes.
func findDate(name string) (date string, start, end int) {
	start = -1
	take := func(year, month, day, from, to int) {
		candidate := fmt.Sprintf("%04d-%02d-%02d", year, month, day)
		if isDate(candidate) && (start < 0 || from < start) {
			date, start, end = candidate, from, to
		}
	}
	number := func(m []int, group int) int {
		n, _ := strconv.Atoi(name[m[2*group]:m[2*group+1]])
		return n
	}
	if m := isoDate.FindStringSubmatchIndex(name); m != nil {
		take(number(m, 1), number(m, 2), number(m, 3), m[2], m[7])
	}
	if m := dayDate.FindStringSubmatchIndex(name); m != nil {
		day, month := number(m, 1), number(m, 2)
		// Month first only where the second number cannot be a month.
		if month > 12 {
			day, month = month, day
		}
		take(number(m, 3), month, day, m[2], m[7])
	}
	if m := writtenDate.FindStringSubmatchIndex(name); m != nil {
		take(number(m, 3), monthNumbers[strings.ToLower(name[m[2]:m[3]])], number(m, 2), m[0], m[1])
	}
	if m := shortDate.FindStringSubmatchIndex(name); m != nil {
		take(2000+number(m, 1), number(m, 2), number(m, 3), m[2], m[7])
	}
	return date, start, end
}

// datedName reads a release name by the date it holds, wherever it stands: the studio is the tag it starts with, else
// its first " - " part, else the few words before the date; what is left are the words.
func datedName(name string) (Info, bool) {
	date, start, end := findDate(name)
	if start < 0 {
		return Info{}, false
	}
	head, tail := name[:start], name[end:]
	// A date inside a bracketed list takes the list with it.
	if open := strings.LastIndexByte(head, '['); open >= 0 && !strings.ContainsRune(head[open:], ']') {
		head = head[:open]
		if closing := strings.IndexByte(tail, ']'); closing >= 0 {
			tail = tail[closing+1:]
		}
	}
	head = strings.TrimRight(head, " ([._-")
	tail = strings.TrimLeft(tail, " )]._-,")

	studio := ""
	for {
		if web := leadingWeb.FindString(head); web != "" {
			head = head[len(web):]
			continue
		}
		m := leadingTag.FindStringSubmatch(head)
		if m == nil {
			break
		}
		head = head[len(m[0]):]
		if tag := strings.TrimSpace(m[1] + m[2]); studio == "" && tag != "" && !noiseTag.MatchString(tag) {
			studio = tag
		}
	}
	guessed := studio == ""
	if guessed {
		if first, rest, found := strings.Cut(head, " - "); found {
			studio, head = first, rest
		} else if len(strings.Fields(head)) <= maxStudioWords {
			studio, head = head, ""
		}
	}
	studio, _, _ = strings.Cut(studio, " / ")
	studio, _, _ = strings.Cut(studio, " | ")
	studio = strings.TrimSpace(studio)
	if lower := strings.ToLower(studio); strings.HasSuffix(lower, ".com") {
		studio = studio[:len(studio)-len(".com")]
	}

	rest := bracketTag.ReplaceAllString(head+" "+tail, " ")
	if cut := qualityStart.FindStringIndex(rest); cut != nil {
		rest = rest[:cut[0]]
	}
	words := strings.Trim(tidy(rest), " -()[")
	if studio == "" || words == "" {
		return Info{}, false
	}
	year, _ := strconv.Atoi(date[:4])
	return Info{Studio: studio, Title: words, Words: words, Date: date, Year: year, guessedStudio: guessed}, true
}
