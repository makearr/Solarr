// Package parseadult reads what a scene's or film's path and a release name say of it: the studio, the title, the day
// or year it came out. The layouts are Stash's and Whisparr's: "[Studio] Title (2020-05-14).mp4" below a studio folder,
// and a scene group's "Studio.20.05.14.Performer.Name.Title.1080p".
package parseadult

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/identify/releasename"
)

// Info is what a name says. Date is yyyy-mm-dd when the name has a day, Year when it has only a year.
type Info struct {
	Studio string
	// PrefixStudio is the studio the words before "Series - Title" are also known as; the parser leaves it empty.
	PrefixStudio string
	Title        string
	Date         string
	Year         int
	// Words are the name's words after the date in a release name, performers and title together: a release does not
	// say where one ends.
	Words string
	// Performer is the name a library file ends in after its date, when it has one.
	Performer string
	Group     string
	// Raw is the title as the name typed it when quality words were taken out of Title, for display; empty otherwise.
	Raw string
	// Season and Episode are the numbering a site gives its own scenes ("Title - S36E29"), kept out of Title because
	// providers carry the bare title; zero when the name has none.
	Season, Episode int
	// Code is the scene code the name carries (CodeKey form).
	Code string
	// DurationSec is the file's own length when it was probed; it tells apart scenes that share a title, studio and day.
	DurationSec int
	// guessedStudio says the studio was read from the name's first part, not from a tag.
	guessedStudio bool
}

var (
	// libraryName is "[Studio] Title (2020-05-14)" or "Title (2018)", with the performer a multi-scene name ends in
	// ("... (2020-05-14) - Ada Vale"): the studio in brackets is optional and may be empty.
	libraryName = regexp.MustCompile(`^(?:\[([^\]]*)\]\s*)?(.*?)\s*\((\d{4})(?:-(\d{2})-(\d{2}))?\)(?:\s*-\s*(.+))?$`)
	// dayFirstName is "03 [Studio] (55501) Names (14 02 2011)": an optional number, the studio in brackets, an optional site id,
	// the words, and a day-first date in parentheses with any of space . _ - / between its parts.
	dayFirstName = regexp.MustCompile(`^(?:\d{1,3}\s+)?(?:\[([^\]]*)\]\s*)?(?:\(\d+\)\s*)?(.*?)\s*\((\d{1,2})[ ._/-](\d{1,2})[ ._/-](\d{4})\)\s*$`)
	// releaseName is "Studio.20.05.14.rest" with a two or four digit year.
	releaseName = regexp.MustCompile(`^([A-Za-z0-9]+)[. _-](\d{4}|\d{2})[. _-](\d{2})[. _-](\d{2})[. _-](.+)$`)
	// indexedName is "[Studio] 2020-05-14 rest", as sites and their indexers list a scene.
	indexedName = regexp.MustCompile(`^\[([^\]]+)\]\s*(\d{4})-(\d{2})-(\d{2})\s+(.+)$`)
	// fileEnding is a file extension a release name may carry; any other dotted tail (".x265-GRP") is part of the name.
	fileEnding = regexp.MustCompile(`(?i)\.(?:mp4|mkv|avi|wmv|mov|m4v|ts|nzb|torrent)$`)
	// qualityStart ends the title words of a release name.
	qualityStart = regexp.MustCompile(`(?i)[. _-](?:2160p|1080p|720p|480p|360p|XXX|WEB(?:-?DL|RIP)?|HDRip|BluRay|MP4|MKV|H\.?26[45]|x26[45])\b`)
	// qualityWord is a resolution or format tag a person types into a library title; a provider's title has none of them.
	qualityWord = regexp.MustCompile(`(?i)\b(?:UHD|4K|8K|FHD|FullHD|HD|VR|60fps|2160p|1080p|720p)\b`)
	// siteNumbering is a trailing "- S36E29" (the dash optional) a studio's own numbering puts after a scene's title.
	// Providers write it with a colon and sometimes spaces: "S33:E12", "S 3:E 5".
	siteNumbering = regexp.MustCompile(`(?i)\s+(?:-\s*)?S\s*(\d{1,3})\s*:?\s*E\s*(\d{1,4})$`)
	// bracketed is a (...) or [...] group of a title.
	bracketed   = regexp.MustCompile(`\(([^()]*)\)|\[([^\[\]]*)\]`)
	groupSuffix = regexp.MustCompile(`-([A-Za-z0-9]{2,12})$`)
	// dashlessGroup is a group a scene release joins with a dot instead of a dash.
	dashlessGroup = regexp.MustCompile(`[. ](PRT)(?:\[XvX\])?$`)
	spaces        = regexp.MustCompile(`\s+`)
	// trailingYear is the release year a plain name ends in.
	trailingYear = regexp.MustCompile(` \(?((?:19|20)\d\d)\)?$`)
)

// ParsePath reads a library file's path below its root: the file's name, and the studio from the folder above the
// scene's own when the name has none.
func ParsePath(relPath string) (Info, bool) {
	segments := strings.Split(path.Clean(relPath), "/")
	base := segments[len(segments)-1]
	info, ok := ParseName(strings.TrimSuffix(base, path.Ext(base)))
	if !ok {
		return Info{}, false
	}
	// Studio/Title (date)/file: the studio is the folder two above the file.
	if info.Studio == "" && len(segments) >= 3 {
		info.Studio = strings.TrimSpace(segments[len(segments)-3])
	}
	return info, true
}

// ParseName reads a name without its extension, in either layout.
func ParseName(name string) (Info, bool) {
	info, ok := parseName(strings.TrimSpace(releasename.Plain(name)))
	info.Code = Code(name)
	return info, ok
}

func parseName(name string) (Info, bool) {
	if match := libraryName.FindStringSubmatch(name); match != nil {
		raw := tidy(match[2])
		title, season, episode := withoutSiteNumbering(withoutQualityWords(raw))
		info := Info{Studio: strings.TrimSpace(match[1]), Title: title, Season: season, Episode: episode, Performer: tidy(match[6])}
		if info.Title != raw {
			info.Raw = raw
		}
		info.Year, _ = strconv.Atoi(match[3])
		if date := match[3] + "-" + match[4] + "-" + match[5]; isDate(date) {
			info.Date = date
		}
		return info, info.Title != ""
	}
	if info, ok := parseDayFirst(name); ok {
		return info, true
	}
	// A file a person named keeps its whole name where its studio would only be a guess from the first part.
	if info, ok := ParseRelease(name); ok && !info.guessedStudio {
		return info, true
	}
	info := plainName(name)
	return info, info.Title != ""
}

// plainName is a name with no studio and date: a scene-style one, which has no spaces, loses its technical half, year
// and group; in a name a person typed those words can be the title's.
func plainName(name string) Info {
	typed := tidy(name)
	cut := qualityStart.FindStringIndex(name)
	if cut == nil || strings.Contains(name, " ") {
		return Info{Title: typed}
	}
	info := Info{Title: tidy(name[:cut[0]])}
	if found := trailingYear.FindStringSubmatch(info.Title); found != nil {
		info.Year, _ = strconv.Atoi(found[1])
		info.Title = strings.TrimSuffix(info.Title, found[0])
	}
	if info.Title == "" {
		return Info{Title: typed}
	}
	info.Raw = typed
	return info
}

// parseDayFirst reads a name whose date is written day first in parentheses; a first part above 12 can only be the day,
// a second above 12 only the day of a month-first date, and two parts of 12 or less are read day first.
func parseDayFirst(name string) (Info, bool) {
	match := dayFirstName.FindStringSubmatch(name)
	if match == nil {
		return Info{}, false
	}
	first, _ := strconv.Atoi(match[3])
	second, _ := strconv.Atoi(match[4])
	day, month := first, second
	if second > 12 && first <= 12 {
		day, month = second, first
	}
	year, _ := strconv.Atoi(match[5])
	date := fmt.Sprintf("%04d-%02d-%02d", year, month, day)
	if !isDate(date) {
		return Info{}, false
	}
	words := tidy(match[2])
	if words == "" {
		return Info{}, false
	}
	return Info{Studio: strings.TrimSpace(match[1]), Title: words, Words: words, Year: year, Date: date}, true
}

// isDate says a yyyy-mm-dd is a day of the calendar.
func isDate(date string) bool {
	_, err := time.Parse(time.DateOnly, date)
	return err == nil
}

// ParseRelease reads a scene group's release name.
func ParseRelease(name string) (Info, bool) {
	name = strings.TrimSpace(fileEnding.ReplaceAllString(releasename.Plain(name), ""))
	match := releaseName.FindStringSubmatch(name)
	if match == nil {
		match = indexedName.FindStringSubmatch(name)
	}
	if match == nil {
		return datedName(name)
	}
	year, _ := strconv.Atoi(match[2])
	if len(match[2]) == 2 {
		year += 2000
		if year > 2040 {
			year -= 100
		}
	}
	date := strconv.Itoa(year) + "-" + match[3] + "-" + match[4]
	if !isDate(date) {
		return datedName(name)
	}
	info := Info{Studio: match[1], Year: year, Date: date}
	rest := match[5]
	group := groupSuffix.FindStringSubmatch(rest)
	if group == nil {
		group = dashlessGroup.FindStringSubmatch(rest)
	}
	if group != nil {
		info.Group = group[1]
		rest = strings.TrimSuffix(rest, group[0])
	}
	if cut := qualityStart.FindStringIndex(rest); cut != nil {
		rest = rest[:cut[0]]
	}
	info.Words = tidy(rest)
	info.Title = info.Words
	return info, info.Words != ""
}

// SiteNumbering splits a scene title into its bare title and the season and episode a studio's own numbering gives it;
// ok is false for a title with none, or that is only the numbering.
func SiteNumbering(title string) (bare string, season, episode int, ok bool) {
	bare, season, episode = withoutSiteNumbering(strings.TrimSpace(title))
	return bare, season, episode, season > 0 || episode > 0
}

// withoutSiteNumbering cuts a trailing site numbering off a title and answers it; a title that is only the numbering stays.
func withoutSiteNumbering(title string) (cleaned string, season, episode int) {
	found := siteNumbering.FindStringSubmatchIndex(title)
	if found == nil || strings.TrimSpace(title[:found[0]]) == "" {
		return title, 0, 0
	}
	season, _ = strconv.Atoi(title[found[2]:found[3]])
	episode, _ = strconv.Atoi(title[found[4]:found[5]])
	return strings.TrimSpace(title[:found[0]]), season, episode
}

// withoutQualityWords takes the quality tags out of a title: a bracket they empty goes, one that keeps other words
// ("(UHD #002)") is unwrapped; a title that is only a quality word stays as typed.
func withoutQualityWords(title string) string {
	if !qualityWord.MatchString(title) {
		return title
	}
	cleaned := bracketed.ReplaceAllStringFunc(title, func(group string) string {
		inner := group[1 : len(group)-1]
		if !qualityWord.MatchString(inner) {
			return group
		}
		return strings.TrimSpace(qualityWord.ReplaceAllString(inner, " "))
	})
	cleaned = spaces.ReplaceAllString(strings.TrimSpace(qualityWord.ReplaceAllString(cleaned, " ")), " ")
	if cleaned == "" {
		return title
	}
	return cleaned
}

// tidy turns separators into spaces and drops a trailing "- Scene 3"-style tail's spacing noise.
func tidy(text string) string {
	text = strings.NewReplacer("_", " ", ".", " ").Replace(text)
	return spaces.ReplaceAllString(strings.TrimSpace(text), " ")
}
