// Package parsemovie turns a movie release or file name into title, year, edition and the ids it names, and reads what
// its encoding claims through parsetv's claim readers (the same video vocabulary as TV).
package parsemovie

import (
	"cmp"
	"html"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
)

// Info is what a movie release or file name says about itself: identity separate from the technical Claims (ADR-18).
type Info struct {
	ReleaseTitle string
	// FolderRelease is the folder's name where the title and year were read from it, not from the file.
	FolderRelease string
	// Title is the movie's name as the release writes it, with the year and everything after it removed.
	Title string
	// AllTitles holds the alternatives of "A / B" and "A AKA B" titles; empty otherwise.
	AllTitles []string
	// Year is the year the name gives, 0 when it gives none.
	Year int
	// Edition is a cut or edition the name states ("Director's Cut", "Extended"), as people write it; empty for the plain film.
	Edition string
	// IMDb and TMDB are ids the name carries ({imdb-tt0000001}, [tmdbid-603]).
	IMDb         string
	TMDB         int64
	ReleaseGroup string
	Claims       parsetv.Claims
	// DurationSec is the file's measured length, which no name states; 0 when it was not probed.
	DurationSec int
}

var (
	imdbRe     = regexp.MustCompile(`(?i)[\[{(]\s*imdb(?:id)?[-= ]?(tt\d+)\s*[\]})]`)
	bareIMDbRe = regexp.MustCompile(`(?i)(?:^|[\s.\[({_-])(tt\d{7,9})(?:$|[\s.\])}_-])`)
	// discFolderRe is a folder that holds one disc or the disc image of the film in the folder above it.
	discFolderRe = regexp.MustCompile(`(?i)^(?:(?:cd|dis[ck]|dvd|bd)[\s._-]*\d{1,2}|video_ts|bdmv|stream|certificate)$`)
	tmdbRe       = regexp.MustCompile(`(?i)[\[{(]\s*tmdb(?:id)?[-= ]?(\d+)\s*[\]})]`)
	editionRe    = regexp.MustCompile(`(?i)[\[{(]\s*edition[-= ]([^\]})]+?)\s*[\]})]`)
	// tagRe takes out the square and curly tags left in a title ("[1080p]", "[YTS.MX]"); parentheses stay part of a
	// title ("Nusjbin or (The Izuxmatnov Tecmeu of Omnesaxho)") unless they hold only the technical half.
	tagRe   = regexp.MustCompile(`[\[{][^\]}]*[\]}]`)
	parenRe = regexp.MustCompile(`\([^)]*\)`)
	yearRe  = regexp.MustCompile(`(?:^|[\s.\[({_-])((?:19|20)\d{2})`)
	// qualityStart is where the technical half of a name begins; titles end before it.
	qualityStart = regexp.MustCompile(`(?i)(?:^|[\s.\[({_-])(?:2160p|1080p|1080i|720p|576p|480p|4k|uhd|bluray|blu-ray|bdrip|brrip|dvdrip|dvd|web[-. ]?dl|webrip|web[-. ](?:x26[45]|h[ .]?26[45]|av1|hevc|avc|ddp?5)|hdtv|hdrip|remux|x26[45]|h[ .]?26[45]|hevc|avc|xvid|divx|proper|repack|multi|truefrench|subbed|dubbed|hd-?cam(?:rip)?|camrip|hd-?ts(?:rip)?|telesync|dvdscr)(?:$|[\s.\])}_-])`)
	// leadingGroupRe is a fansub group's tag before the title; openTailRe what is left of a tag the cut split;
	// versionTailRe a fansub's revision.
	leadingGroupRe = regexp.MustCompile(`^\s*\[[^\]]*\][\s._-]*`)
	openTailRe     = regexp.MustCompile(`\s*[\[({][^\])}]*$`)
	versionTailRe  = regexp.MustCompile(`(?i)\s+v[2-9]$`)
	akaRe          = regexp.MustCompile(`(?i)\s+(?:aka|a\.k\.a\.?|/)\s+`)
	extensions     = map[string]bool{
		".mkv": true, ".mp4": true, ".avi": true, ".m4v": true, ".mov": true, ".wmv": true, ".ts": true, ".m2ts": true,
		".iso": true, ".mpg": true, ".mpeg": true, ".webm": true, ".flv": true, ".vob": true, ".nzb": true,
	}
)

// Parse reads a movie release name or a file name (with or without its extension).
func Parse(name string) (Info, bool) { return ParseAt(name, 0) }

// ParseAt is Parse for a caller that knows the year: a year token beyond thisYear+1 is part of the title
// ("Sample.Runner.2049.1080p"). thisYear 0 accepts every year.
func ParseAt(name string, thisYear int) (Info, bool) {
	key := parsedKey{name: name, thisYear: thisYear}
	parsed.Lock()
	cached, found := parsed.results[key]
	parsed.Unlock()
	if found {
		return cached.info.clone(), cached.ok
	}
	info, ok := parse(name, thisYear)
	parsed.Lock()
	if len(parsed.results) >= maxParsed {
		clear(parsed.results)
	}
	parsed.results[key] = parsedResult{info: info.clone(), ok: ok}
	parsed.Unlock()
	return info, ok
}

// parsed remembers recent answers, as parsetv.Parse does: a feed lists mostly what it listed last time, and reading the
// claims is most of a hundred regular expressions.
var parsed = struct {
	sync.Mutex
	results map[parsedKey]parsedResult
}{results: map[parsedKey]parsedResult{}}

type parsedKey struct {
	name     string
	thisYear int
}

// maxParsed bounds the cache; one past it starts it over.
const maxParsed = 8192

type parsedResult struct {
	info Info
	ok   bool
}

// clone copies the slices, so a caller changing what it was given cannot change what the next caller is.
func (info Info) clone() Info {
	info.AllTitles = slices.Clone(info.AllTitles)
	info.Claims.Languages = slices.Clone(info.Claims.Languages)
	return info
}

func parse(name string, thisYear int) (Info, bool) {
	info := Info{ReleaseTitle: name}
	work := parsetv.WithoutSiteTags(strings.TrimSpace(html.UnescapeString(name)))
	if extensions[strings.ToLower(path.Ext(work))] {
		work = strings.TrimSuffix(work, path.Ext(work))
	}
	if releasename.Hashed(work) {
		return info, false
	}
	work = readIDs(&info, work)
	work, fansub := withoutLeadingGroup(work, thisYear)
	work = readEdition(&info, work, thisYear)
	info.Claims = parsetv.ParseClaims(work)
	info.ReleaseGroup = parsetv.ParseReleaseGroup(cmp.Or(fansub.name, work))

	titlePart, year := splitTitle(work, thisYear)
	info.Year = year
	title := openTailRe.ReplaceAllString(cleanSeparators(titlePart), "")
	if fansub.name != "" {
		title = versionTailRe.ReplaceAllString(title, "")
	}
	if year == 0 {
		title = withoutTrailingLanguageTags(title)
	}
	if title == "" {
		return info, false
	}
	info.Title, info.AllTitles = splitAlternatives(title)
	info.addCutTitles()
	return info, true
}

// ParsePath reads a library or download path: the file name first; when it names no year the folder it is in
// ("Title (2001)/movie.mkv") supplies the title and year. Ids the file name lacks come from the folder
// ("Title (2001) {tmdb-1}/Title.mkv"), and from the film folder above a disc folder.
func ParsePath(rel string) (Info, bool) { return ParsePathAt(rel, 0) }

// ParsePathAt is ParsePath for a caller that knows the year, as ParseAt is for Parse.
func ParsePathAt(rel string, thisYear int) (Info, bool) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	info, ok := parsePathNames(rel, thisYear)
	if !ok {
		return info, ok
	}
	if info.IMDb == "" || info.TMDB == 0 {
		if folder, found := ParseFolderAt(rel, thisYear); found {
			info = info.withIDsOf(folder)
		}
		if parent, found := parseDiscParent(rel, thisYear); found {
			info = info.withIDsOf(parent)
		}
	}
	return info, ok
}

// withIDsOf fills the ids this name lacks from other's; an id the name carries wins.
func (info Info) withIDsOf(other Info) Info {
	if info.IMDb == "" {
		info.IMDb = other.IMDb
	}
	if info.TMDB == 0 {
		info.TMDB = other.TMDB
	}
	return info
}

// parseDiscParent reads the folder above a disc folder ("Film (2010) {tmdb-1}/Disc 1/x.mkv").
func parseDiscParent(rel string, thisYear int) (Info, bool) {
	dir, _ := path.Split(rel)
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if !discFolderRe.MatchString(parts[i]) {
			return ParseAt(parts[i], thisYear)
		}
	}
	return Info{}, false
}

func parsePathNames(rel string, thisYear int) (Info, bool) {
	dir, file := path.Split(rel)
	info, ok := ParseAt(file, thisYear)
	if ok && info.Year != 0 {
		return info, true
	}
	folder := path.Base(strings.TrimSuffix(dir, "/"))
	if folder == "" || folder == "." || folder == "/" {
		return info, ok
	}
	if fromFolder, folderOK := ParseAt(folder, thisYear); folderOK && (fromFolder.Year != 0 || !ok) {
		fromFolder.FolderRelease, fromFolder.ReleaseTitle = fromFolder.ReleaseTitle, info.ReleaseTitle
		if info.Claims.HasQuality() || !fromFolder.Claims.HasQuality() {
			fromFolder.Claims = info.Claims
		}
		if info.ReleaseGroup != "" {
			fromFolder.ReleaseGroup = info.ReleaseGroup
		}
		if info.Edition != "" {
			fromFolder.Edition = info.Edition
		}
		return fromFolder, true
	}
	return info, ok
}

// ParseFolderAt reads the name of the folder a path sits in, for a file named differently from its folder: the folder is
// then the second opinion on which film it is.
func ParseFolderAt(rel string, thisYear int) (Info, bool) {
	dir, _ := path.Split(strings.ReplaceAll(rel, "\\", "/"))
	folder := path.Base(strings.TrimSuffix(dir, "/"))
	if folder == "" || folder == "." || folder == "/" {
		return Info{}, false
	}
	return ParseAt(folder, thisYear)
}

func readIDs(info *Info, work string) string {
	if m := imdbRe.FindStringSubmatch(work); m != nil {
		info.IMDb = strings.ToLower(m[1])
		work = imdbRe.ReplaceAllString(work, " ")
	}
	if m := tmdbRe.FindStringSubmatch(work); m != nil {
		info.TMDB, _ = strconv.ParseInt(m[1], 10, 64)
		work = tmdbRe.ReplaceAllString(work, " ")
	}
	if info.IMDb == "" {
		if m := bareIMDbRe.FindStringSubmatch(work); m != nil {
			info.IMDb = strings.ToLower(m[1])
			work = bareIMDbRe.ReplaceAllString(work, " ")
		}
	}
	return work
}

// readEdition takes an explicit {edition-...} tag, else the first edition word of the name.
func readEdition(info *Info, work string, thisYear int) string {
	if m := editionRe.FindStringSubmatch(work); m != nil {
		info.Edition = strings.TrimSpace(m[1])
		return editionRe.ReplaceAllString(work, " ")
	}
	cut := qualityStartIndex(work)
	// With a year, the title is known: an edition word inside it ("Uncut Gems", "Final Cut") is the title's, not an edition.
	titleEnd := 0
	if title, year := splitTitle(work, thisYear); year != 0 {
		titleEnd = strings.Index(work, title) + len(title)
	}
	for _, edition := range releasename.Words {
		if edition.Name == "Deluxe" {
			continue
		}
		for _, loc := range edition.Match.FindAllStringIndex(work, -1) {
			if loc[0] >= titleEnd && (cut < 0 || loc[0] <= cut+1 || cut == 0) {
				info.Edition = edition.Name
				return work
			}
		}
	}
	return work
}

func qualityStartIndex(work string) int {
	if loc := qualityStart.FindStringIndex(work); loc != nil {
		return loc[0]
	}
	return -1
}

// splitTitle cuts the name at its year, or where the technical half begins; the year is the last one before that
// point that has a title in front of it, so "2001 A Cfago Utenkoa 1968" and "Sample Runner 2049 (2017)" read right.
func splitTitle(work string, thisYear int) (title string, year int) {
	limit := len(work)
	if cut := qualityStartIndex(work); cut >= 0 {
		limit = cut
	}
	scan := work[:limit]
	matches := yearTokens(scan, thisYear)
	for i := len(matches) - 1; i >= 0; i-- {
		start, end := matches[i][0], matches[i][1]
		if strings.TrimSpace(scan[:start]) == "" && i != 0 {
			continue
		}
		before := strings.Trim(scan[:start], " ._-([{")
		if before == "" {
			if len(matches) == 1 {
				// A name that is only a year ("2012", "1917") is that title.
				return scan[start:end], mustYear(scan[start:end])
			}
			continue
		}
		return before, mustYear(scan[start:end])
	}
	return strings.TrimSpace(scan), 0
}

// fansubName is the name a leading group tag was taken from; empty when it had none.
type fansubName struct{ name string }

// withoutLeadingGroup takes off a "[group]" that stands before a title. One followed by no letter ("[REC] 2") is the title.
func withoutLeadingGroup(work string, thisYear int) (string, fansubName) {
	rest := leadingGroupRe.ReplaceAllString(work, "")
	if rest == work {
		return work, fansubName{}
	}
	title, _ := splitTitle(rest, thisYear)
	if !strings.ContainsFunc(title, unicode.IsLetter) {
		return work, fansubName{}
	}
	return rest, fansubName{name: work}
}

// addCutTitles keeps the title as typed and adds it without the edition words it ends in: "Film EXTENDED 2013" names
// either a film called so or the extended cut of "Film", and matching decides.
func (info *Info) addCutTitles() {
	titles := info.AllTitles
	if len(titles) == 0 {
		titles = []string{info.Title}
	}
	var cut []string
	for _, title := range titles {
		bare, edition := withoutEditionTail(title)
		if bare == title || leftOver[strings.ToLower(bare)] {
			continue
		}
		cut = append(cut, bare)
		info.Edition = cmp.Or(info.Edition, edition)
	}
	if len(cut) > 0 {
		titles = append(titles, cut...)
		info.AllTitles = titles
	}
}

// leftOver are what remains of a title that is only edition words behind an article.
var leftOver = map[string]bool{"": true, "a": true, "an": true, "the": true, "der": true, "die": true, "das": true, "le": true, "la": true}

func withoutEditionTail(title string) (string, string) {
	edition := ""
	for {
		before := title
		for _, word := range releasename.Words {
			found := word.Match.FindAllStringIndex(title, -1)
			if len(found) == 0 || found[len(found)-1][1] != len(title) || found[len(found)-1][0] == 0 {
				continue
			}
			title, edition = strings.TrimRight(title[:found[len(found)-1][0]], " -._([{"), word.Name
			break
		}
		if title == before {
			return title, edition
		}
	}
}

// languageTags are the words a release adds after a yearless title to say which language it carries.
var languageTags = map[string]bool{
	"french": true, "truefrench": true, "vof": true, "vff": true, "vfq": true, "vfi": true, "vostfr": true, "german": true, "nordic": true,
	"swedish": true, "danish": true, "norwegian": true, "finnish": true, "dutch": true, "italian": true, "spanish": true,
	"latino": true, "castellano": true, "portuguese": true, "dual": true, "multi": true, "russian": true, "polish": true, "turkish": true,
}

// soundTags follow a language word in a name's technical tail ("German DL AC3"); alone they may be a title's word.
var soundTags = map[string]bool{"dl": true, "ml": true, "ac3": true, "ac3d": true, "eac3": true, "dts": true, "md": true, "ld": true, "dubbed": true}

// withoutTrailingLanguageTags cuts the language words a name ends its title with when no year ends it ("Title FRENCH").
func withoutTrailingLanguageTags(title string) string {
	words := strings.Fields(title)
	cut := len(words)
	for at := len(words) - 1; at > 0; at-- {
		word := strings.ToLower(strings.Trim(words[at], ".-_()[]"))
		if languageTags[word] {
			cut = at
		} else if !soundTags[word] {
			break
		}
	}
	return strings.Join(words[:cut], " ")
}

// yearTokens are the spans of the four-digit years in text that stand alone, so "2049.2017" holds two.
func yearTokens(text string, thisYear int) [][2]int {
	var spans [][2]int
	for _, m := range yearRe.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[2], m[3]
		if end < len(text) && !strings.ContainsRune(" .,])}_-", rune(text[end])) {
			continue
		}
		if thisYear != 0 && mustYear(text[start:end]) > thisYear+1 {
			continue
		}
		spans = append(spans, [2]int{start, end})
	}
	return spans
}

func mustYear(text string) int {
	year, _ := strconv.Atoi(text)
	return year
}

// cleanSeparators turns the dots and underscores a scene name uses for spaces into spaces, keeping a name that already
// has spaces as it is, and drops what is left of tags and a trailing dash.
func cleanSeparators(title string) string {
	title = tagRe.ReplaceAllStringFunc(title, func(tag string) string {
		if len(yearTokens(tag, 0)) > 0 {
			return tag
		}
		return " "
	})
	title = parenRe.ReplaceAllStringFunc(title, func(tag string) string {
		if strings.TrimSpace(strings.Trim(tag, "()")) == "" || qualityStartIndex(tag) >= 0 && len(yearTokens(tag, 0)) == 0 {
			return " "
		}
		return tag
	})
	if !strings.Contains(strings.TrimSpace(title), " ") {
		title = strings.NewReplacer(".", " ", "_", " ").Replace(title)
	} else {
		title = strings.ReplaceAll(title, "_", " ")
	}
	title = strings.Join(strings.Fields(title), " ")
	return strings.Trim(title, " -.")
}

// splitAlternatives reads "A / B" and "A AKA B" as one movie under several names, the first being the title; a
// parenthesised phrase stays in the title, since many titles have one.
func splitAlternatives(title string) (string, []string) {
	if parts := akaRe.Split(title, -1); len(parts) > 1 {
		return strings.TrimSpace(parts[0]), trimAll(parts)
	}
	return title, nil
}

func trimAll(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// Release is how the name was released.
func (info Info) Release() releasename.Release {
	release := releasename.Read(info.ReleaseTitle, info.ReleaseGroup)
	release.Edition, release.Cut = "", ""
	for _, word := range releasename.Words {
		if word.Name == info.Edition && !word.Cut {
			release.Edition = info.Edition
		}
	}
	if release.Edition == "" {
		release.Cut = info.Edition
	}
	return release
}
