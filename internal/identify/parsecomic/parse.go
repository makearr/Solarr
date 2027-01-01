// Package parsecomic reads series, year, issue, volume, chapter, format, source and group from comic and manga file, folder and release names.
package parsecomic

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/releasename"
)

// Claim is what one name says; it is a claim until a file's own metadata or probe confirms it.
type Claim struct {
	Series string
	// SeriesWithYear is set where Year was a bare word at the series' end, which may be part of its name.
	SeriesWithYear string
	Year           int
	// IssueNumber and IssueEnd are as printed minus leading zeros ("1", "1.5", "1AU", "-1", "0"); IssueEnd is set for a range.
	IssueNumber, IssueEnd string
	Volume, VolumeEnd     int
	// Chapter and ChapterEnd keep a decimal ("123.5").
	Chapter, ChapterEnd string
	// Format is tpb, hc, gn, omnibus, annual, one-shot or special.
	Format    string
	Publisher string
	// Source is digital, webrip, scan, c2c or hybrid.
	Source string
	Group  string
	// Edition is deluxe, facsimile, fixed, repack, proper or remastered.
	Edition      string
	Language     string
	PageSizeHint int
	Extension    string
	// OfTotal is the "(of 6)" count.
	OfTotal int
	// Complete is set by a "Complete", "Complete Series" or "Collection" ending the title: every part of the series.
	Complete bool
}

var archiveExtensions = map[string]bool{"cbz": true, "cbr": true, "cb7": true, "cbt": true, "pdf": true, "epub": true, "zip": true, "rar": true, "7z": true, "tar": true}

var (
	bracketPattern = regexp.MustCompile(`[\[(][^\])\[(]*[\])]`)
	yearBracket    = regexp.MustCompile(`^(?:19|20)\d{2}$`)
	// dateBracket is a cover date or a span of years; the first year counts.
	dateBracket    = regexp.MustCompile(`(?i)^(?:(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\.?,?\s+)?((?:19|20)\d{2})(?:(?:-\d{2}){1,2}|\s?-\s?(?:19|20)\d{2})?$`)
	volumeBracket  = regexp.MustCompile(`(?i)^(?:v|vol\.?|volume)\s?(\d{1,3})$`)
	ofPattern      = regexp.MustCompile(`(?i)^of\s?(\d{1,3})$`)
	pixelPattern   = regexp.MustCompile(`(?i)^(\d{3,5})\s?px$`)
	chapterPattern = regexp.MustCompile(`(?i)(?:^|\s)(?:chapters?|chp\.?|ch\.?|ep\.|c)\s?(\d+(?:\.\d+)?)(?:v\d)?(?:\s?-\s?(?:chapter|ch\.?|c)?\s?(\d+(?:\.\d+)?))?(?:\s|$)`)
	volumePattern  = regexp.MustCompile(`(?i)(?:^|\s)(?:volume|vol\.?|v)\s?(0\d{3}|\d{1,3})(?:\s?-\s?v?(\d{1,3}))?(?:\s|$)`)
	// tomePattern is the European volume; a single "T" needs a title before it.
	tomePattern     = regexp.MustCompile(`(?i)\s(?:tome|t)\s?(\d{1,3})(?:\s|$)`)
	annualPattern   = regexp.MustCompile(`(?i)(?:^|\s)(annual|special)(?:\s+#?(\d{1,3}))?(?:\s|$)`)
	formatPattern   = regexp.MustCompile(`(?i)(?:^|\s)(tpb|hc|hardcover|gn|graphic novel|omnibus|one[- ]?shot)(?:\s|$)`)
	hashPattern     = regexp.MustCompile(`(?:^|\s)#\s?(-?\d+(?:\.\d+)?[A-Za-z]{0,3}|½)(?:\s?-\s?(\d+(?:\.\d+)?))?(?:\s|$)`)
	trailingPattern = regexp.MustCompile(`(?:^|\s)(-?\d+(?:\.\d+)?(?:\.?[A-Z]{1,3}|[a-z])?|½)(?:\s?-\s?(\d+(?:\.\d+)?))?\s*$`)
	facsimileWords  = regexp.MustCompile(`(?i)(?:^|\s)facsimile(?:\s+edition)?(?:\s|$)`)
	completeTail    = regexp.MustCompile(`(?i)^(.*\S)\s+(?:complete(?:\s+(?:series|collection|set|run))?|collection)\s*$`)
	yearTail        = regexp.MustCompile(`^(.*\S)\s+(19\d{2}|20[0-3]\d)\s*$`)
	decimalDot      = regexp.MustCompile(`^\d{1,2}(?:\D|$)`)
	markerDot       = regexp.MustCompile(`([A-Za-z0-9])\.([vVcC]\d)`)
	// downloadTail is what a download site or a doubled extension leaves behind the name's brackets.
	downloadTail = regexp.MustCompile(`(?i)\s(?:[a-z0-9-]+\.(?:info|com|org|net)|cbr|cbz)\s*$`)
)

// The release and reading-order shapes are ported from Comicarr's _release_title.py (ATTRIBUTION.md).
var (
	// comicEbook is how a Usenet group closes a comic's name; a novel says neither "comic" nor "manga" there.
	comicEbook = regexp.MustCompile(`(?i)^(.*?)((?:\s(?:(?:19|20)\d{2}|german|french|spanish|italian|dutch|english|japanese|hybrid|digital|retail))*)\s(?:comics?|manga)((?:\s(?:hybrid|digital|retail))*)\sebook(?:-(\S+))?$`)
	// publisherDash is a publisher glued before the series in a release name, publisherComics one written out before it.
	publisherDash   = regexp.MustCompile(`(?i)^(marvel|dc|image|idw|dark horse|boom|dynamite|valiant|oni press|titan|vertigo)-`)
	publisherComics = regexp.MustCompile(`(?i)^(marvel|dc|image|idw|dark horse)\s+comics\s+-\s+`)
	// readingOrder is a zero-padded number or a cover month before the series.
	readingOrder = regexp.MustCompile(`^(0\d{1,3}|(?:19|20)\d{2}(?:0[1-9]|1[0-2]))\s?-\s+`)
	noIssue      = regexp.MustCompile(`(?i)^(.*\S)\s(?:((?:19|20)\d{2})\s)?no\.?\s?(\d{1,3})(?:\s((?:19|20)\d{2}))?$`)
)

// What stands around an issue number; each is taken off before the markers are read.
var (
	// yearVolume is a run named by its first year ("v2019", "Vol.2000").
	yearVolume   = regexp.MustCompile(`(?i)(^|\s)(?:volume|vol\.?|v|t)\s?((?:19|20)\d{2})(\s|$)`)
	dashRange    = regexp.MustCompile(`(\d)\s*[–—]\s*(\d)`)
	countOf      = regexp.MustCompile(`(?i)(^|\s)(#?\d{1,3})\s?of\s?(\d{1,3})(?:\s+covers)?(\s|$)`)
	issueWord    = regexp.MustCompile(`(?i)(^|\s)issue\s+#?(-?\d)`)
	scanTags     = regexp.MustCompile(`(?i)(\s#?\d+(?:\.\d+)?)((?:\s+(?:c2c|ctc|\d{1,4}p|\d\dfc))+)(\s|$)`)
	volumeJoint  = regexp.MustCompile(`(?i)(v\d{1,3})-(c\d)`)
	hyphenNumber = regexp.MustCompile(`(?i)^(.*?[a-z].*?)-((?:chapter|ch|c)-?)?(\d{1,4})$`)
	joinedGroup  = regexp.MustCompile(`(\s\d{2,4})\s([A-Z][A-Z0-9-]+)$`)
	// subtitle follows a number that is marked or zero-padded; "Apollo 11 - The Landing" keeps its words.
	subtitle = regexp.MustCompile(`^(.+?\s(?:#-?\d+(?:\.\d+)?[A-Za-z]{0,3}|0\d{1,2}(?:\.\d+)?))\s+-\s+\p{L}.*$`)
)

// markerWords spell the volume and chapter words of other scripts as "v" and "c", ported from Kapowarr's and Kavita's
// word tables (ATTRIBUTION.md).
var markerWords = []struct {
	pattern *regexp.Regexp
	marker  string
}{
	{regexp.MustCompile(`(?:第|제)\s*(\d+(?:-\d+)?)\s*[巻卷册권]`), " v $1 "},
	{regexp.MustCompile(`(\d+(?:-\d+)?)\s*[巻卷권]`), " v $1 "},
	{regexp.MustCompile(`(?:[卷册]|[Тт]ом(?:а|a)?|เล่ม(?:ที่)?)\s*(\d+(?:-\d+)?)`), " v $1 "},
	{regexp.MustCompile(`(\d+(?:-\d+)?)\s*[Тт]ом`), " v $1 "},
	{regexp.MustCompile(`(?:[Гг]лава|ตอนที่)\s*(\d+(?:\.\d+)?)`), " c $1 "},
	{regexp.MustCompile(`(?:第\s*)?(\d+(?:\.\d+)?(?:-\d+)?)\s*(?:[話话화회]|[Гг]лава)`), " c $1 "},
}

var publishers = map[string]string{"marvel": "Marvel", "dc": "DC", "image": "Image", "dark horse": "Dark Horse", "idw": "IDW", "boom": "Boom", "viz": "Viz", "kodansha": "Kodansha", "yen press": "Yen Press", "seven seas": "Seven Seas", "dynamite": "Dynamite", "oni press": "Oni Press"}

var languages = map[string]string{"english": "en", "eng": "en", "en": "en", "fr": "fr", "de": "de", "es": "es", "it": "it", "pt": "pt", "japanese": "ja", "jp": "ja", "jpn": "ja", "french": "fr", "german": "de", "spanish": "es", "italian": "it", "korean": "ko", "chinese": "zh", "dutch": "nl"}

// Parse reads a file name (with or without directories), a folder name or a release name.
func Parse(name string) Claim {
	var c Claim
	base := releasename.Plain(path.Base(strings.ReplaceAll(name, "\\", "/")))
	if dot := strings.LastIndex(base, "."); dot > 0 {
		if ext := strings.ToLower(base[dot+1:]); archiveExtensions[ext] {
			c.Extension = ext
			base = base[:dot]
		}
	}
	if releasename.Hashed(base) {
		return c
	}
	rest := downloadTail.ReplaceAllString(c.takeBrackets(base), "")
	// A bracket taken out of a dotted name leaves a space that says nothing about how the name is written.
	written := strings.TrimSpace(bracketPattern.ReplaceAllString(base, ""))
	joined := !strings.Contains(written, " ")
	if joined {
		rest = dotsToSpaces(volumeJoint.ReplaceAllString(rest, "$1 $2"))
	}
	rest = markerDot.ReplaceAllString(rest, "$1 $2")
	rest = strings.Join(strings.Fields(strings.ReplaceAll(rest, "_", " ")), " ")
	if joined {
		rest = c.takeJoined(rest, strings.Contains(written, "_"))
	}
	for _, word := range markerWords {
		rest = word.pattern.ReplaceAllString(rest, word.marker)
	}
	rest = strings.Join(strings.Fields(rest), " ")
	rest, order, tailYear := c.takeShape(rest)
	rest = c.takeTitleMarkers(rest)
	c.Series = strings.Trim(rest, " -:–—")
	if c.Year == 0 {
		c.Year = tailYear
	}
	if order != "" && c.IssueNumber == "" && c.Volume == 0 && c.Chapter == "" {
		c.IssueNumber = trimZeros(order)
	}
	return c
}

// takeShape takes off what stands around the series and issue: a release group's closing words, a publisher or a
// reading-order number in front, "No 08". It returns the rest, the reading-order number and the closing words' year.
func (c *Claim) takeShape(rest string) (_ string, order string, tailYear int) {
	if m := comicEbook.FindStringSubmatch(rest); m != nil {
		rest, c.Group = m[1], m[4]
		for _, word := range strings.Fields(strings.ToLower(m[2] + m[3])) {
			switch {
			case yearBracket.MatchString(word):
				tailYear, _ = strconv.Atoi(word)
			case languages[word] != "":
				c.Language = languages[word]
			case word != "retail":
				c.Source = word
			}
		}
		if p := publisherDash.FindStringSubmatch(rest); p != nil {
			rest, c.Publisher = rest[len(p[0]):], publishers[strings.ToLower(p[1])]
		}
	}
	if p := publisherComics.FindStringSubmatch(rest); p != nil {
		rest, c.Publisher = rest[len(p[0]):], publishers[strings.ToLower(p[1])]
	}
	if m := readingOrder.FindStringSubmatch(rest); m != nil {
		rest = rest[len(m[0]):]
		if len(m[1]) <= 4 {
			order = m[1]
		}
	}
	rest = c.takeAffixes(rest, &tailYear)
	if m := noIssue.FindStringSubmatch(rest); m != nil && (m[3][0] == '0' || tailYear > 0 || m[2]+m[4] != "") {
		rest = strings.TrimSpace(m[1] + " " + m[2] + " #" + m[3])
		if tailYear == 0 {
			tailYear, _ = strconv.Atoi(m[4])
		}
	}
	return rest, order, tailYear
}

// takeJoined reads what only a name written without spaces does: a group after "_", a number after "-".
func (c *Claim) takeJoined(rest string, underscored bool) string {
	if underscored {
		if m := joinedGroup.FindStringSubmatch(rest); m != nil && c.Group == "" {
			rest, c.Group = strings.TrimSuffix(rest, " "+m[2]), m[2]
		}
	}
	if m := hyphenNumber.FindStringSubmatch(rest); m != nil && !strings.Contains(rest, " ") {
		rest = strings.Join(strings.Fields(m[1]+" "+strings.TrimSuffix(m[2], "-")+" "+m[3]), " ")
	}
	return strings.ReplaceAll(rest, "- ", " - ")
}

// takeAffixes takes off the counts, tags, year-named run and story title around an issue number.
func (c *Claim) takeAffixes(rest string, tailYear *int) string {
	rest = dashRange.ReplaceAllString(rest, "$1-$2")
	rest = strings.NewReplacer(" – ", " - ", " — ", " - ").Replace(rest)
	if m := countOf.FindStringSubmatch(rest); m != nil {
		c.OfTotal, _ = strconv.Atoi(m[3])
		rest = countOf.ReplaceAllString(rest, "$1$2$4")
	}
	if m := scanTags.FindStringSubmatch(rest); m != nil {
		if strings.Contains(strings.ToLower(m[2]), "c2c") {
			c.Source = "c2c"
		}
		rest = scanTags.ReplaceAllString(rest, "$1$3")
	}
	if m := yearVolume.FindStringSubmatch(rest); m != nil {
		*tailYear, _ = strconv.Atoi(m[2])
		rest = strings.TrimSpace(yearVolume.ReplaceAllString(rest, "$1$3"))
	}
	rest = issueWord.ReplaceAllString(rest, "$1#$2")
	// After a chapter marker the words are the chapter's own, numbers included.
	if !chapterPattern.MatchString(rest) {
		rest = subtitle.ReplaceAllString(rest, "$1")
	}
	return rest
}

// FormatOf is the format a ComicInfo Format word names, "" for an ordinary issue.
func FormatOf(word string) string {
	switch low := strings.ToLower(strings.TrimSpace(word)); low {
	case "annual", "special", "tpb", "hc", "gn", "omnibus":
		return low
	case "trade paperback":
		return "tpb"
	case "hardcover", "graphic novel", "one-shot", "one shot", "oneshot":
		return formatKey(low)
	}
	return ""
}

// dotsToSpaces turns the dots of a dotted release name into spaces, keeping a decimal such as "1.5".
func dotsToSpaces(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		keep := s[i] != '.' || i > 0 && s[i-1] >= '0' && s[i-1] <= '9' && decimalDot.MatchString(s[i+1:])
		if keep {
			b.WriteByte(s[i])
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// takeBrackets classifies every bracketed group and returns the name without them.
func (c *Claim) takeBrackets(base string) string {
	var unclassified []string
	leading := ""
	for _, loc := range bracketPattern.FindAllStringIndex(base, -1) {
		inner := strings.TrimSpace(base[loc[0]+1 : loc[1]-1])
		if !c.classify(inner) && inner != "" {
			if loc[0] == 0 && base[0] == '[' {
				leading = inner
			} else {
				unclassified = append(unclassified, inner)
			}
		}
	}
	switch {
	case leading != "":
		c.Group = leading
	case len(unclassified) > 0:
		c.Group = unclassified[len(unclassified)-1]
	}
	return bracketPattern.ReplaceAllString(base, " ")
}

// classify records a recognised bracket word and reports whether it was one.
func (c *Claim) classify(inner string) bool {
	low := strings.ToLower(inner)
	switch {
	case yearBracket.MatchString(inner):
		c.Year, _ = strconv.Atoi(inner)
	case dateBracket.MatchString(inner):
		// A bare year said elsewhere is the series'; a full date is the issue's.
		if c.Year == 0 {
			c.Year, _ = strconv.Atoi(dateBracket.FindStringSubmatch(inner)[1])
		}
	case volumeBracket.MatchString(inner):
		c.Volume, _ = strconv.Atoi(volumeBracket.FindStringSubmatch(inner)[1])
	case ofPattern.MatchString(inner):
		c.OfTotal, _ = strconv.Atoi(ofPattern.FindStringSubmatch(inner)[1])
	case pixelPattern.MatchString(inner):
		c.PageSizeHint, _ = strconv.Atoi(pixelPattern.FindStringSubmatch(inner)[1])
	case strings.HasPrefix(low, "digital"):
		c.Source = "digital"
		// "Digital-FR" says the language too.
		if code := languages[strings.TrimPrefix(low, "digital-")]; code != "" {
			c.Language = code
		}
	case low == "webrip" || low == "web-rip" || low == "web":
		c.Source = "webrip"
	case low == "scan" || low == "scans" || low == "scanned":
		c.Source = "scan"
	case low == "c2c" || low == "cover to cover":
		c.Source = "c2c"
	case low == "hybrid":
		c.Source = "hybrid"
	case low == "hd" || low == "sd" || low == "hq":
	case low == "deluxe" || low == "fixed" || low == "repack" || low == "proper" || low == "remastered":
		c.Edition = low
	case publishers[low] != "":
		c.Publisher = publishers[low]
	case languages[low] != "":
		c.Language = languages[low]
	default:
		return false
	}
	return true
}

// takeTitleMarkers pulls annual, format, volume, chapter and issue markers off the remaining text and returns the series text.
// Text after a volume or chapter marker is that volume's own title: only an issue number is read from it.
func (c *Claim) takeTitleMarkers(rest string) string {
	if m := annualPattern.FindStringSubmatch(rest); m != nil {
		c.Format = strings.ToLower(m[1])
		c.IssueNumber = trimZeros(m[2])
		rest = annualPattern.ReplaceAllString(rest, " ")
	}
	if m := formatPattern.FindStringSubmatch(rest); m != nil {
		c.Format = formatKey(m[1])
		rest = formatPattern.ReplaceAllString(rest, " ")
	}
	// A facsimile reprints an issue: the words are about the printing, not part of the series' name.
	if facsimileWords.MatchString(rest) {
		c.Edition = "facsimile"
		rest = facsimileWords.ReplaceAllString(rest, " ")
	}
	rest = strings.TrimSpace(rest)
	if m := completeTail.FindStringSubmatch(rest); m != nil {
		c.Complete = true
		rest = m[1]
	}
	title, after := rest, ""
	cut := len(rest)
	for _, re := range []*regexp.Regexp{chapterPattern, volumePattern, tomePattern} {
		if loc := re.FindStringIndex(rest); loc != nil && loc[0] < cut {
			cut = loc[0]
		}
	}
	if cut < len(rest) {
		title, after = strings.TrimSpace(rest[:cut]), rest[cut:]
		if m := chapterPattern.FindStringSubmatch(after); m != nil {
			c.Chapter, c.ChapterEnd = trimZeros(m[1]), trimZeros(m[2])
			after = chapterPattern.ReplaceAllString(after, " ")
		}
		if m := volumePattern.FindStringSubmatch(after); m != nil {
			c.Volume, _ = strconv.Atoi(m[1])
			c.VolumeEnd, _ = strconv.Atoi(m[2])
			after = volumePattern.ReplaceAllString(after, " ")
		}
		if m := tomePattern.FindStringSubmatch(" " + strings.TrimSpace(after)); m != nil {
			c.Volume, _ = strconv.Atoi(m[1])
			after = tomePattern.ReplaceAllString(" "+strings.TrimSpace(after), " ")
		}
		after = strings.TrimSpace(after)
		if c.IssueNumber == "" {
			c.takeIssue(&after, true)
		}
	} else if c.IssueNumber == "" {
		c.takeIssue(&title, false)
	}
	if m := yearTail.FindStringSubmatch(title); m != nil && c.Year == 0 {
		c.Year, _ = strconv.Atoi(m[2])
		c.SeriesWithYear = strings.Trim(title, " -:–—")
		title = m[1]
		if c.IssueNumber == "" && cut == len(rest) {
			c.takeIssue(&title, false)
		}
	}
	return title
}

// takeIssue reads a "#12" or a trailing bare number and removes it from text.
func (c *Claim) takeIssue(text *string, alone bool) {
	if m := hashPattern.FindStringSubmatch(*text); m != nil {
		c.IssueNumber, c.IssueEnd = trimZeros(m[1]), trimZeros(m[2])
		*text = strings.TrimSpace(hashPattern.ReplaceAllString(*text, " "))
	} else if m := trailingPattern.FindStringSubmatch(*text); m != nil && c.takeTrailingNumber(*text, m, alone) {
		*text = strings.TrimSpace(trailingPattern.ReplaceAllString(*text, " "))
	}
}

// takeTrailingNumber accepts a bare trailing number unless it is the only word of a title or a lone year.
func (c *Claim) takeTrailingNumber(rest string, m []string, alone bool) bool {
	if !alone && strings.TrimSpace(rest) == strings.TrimSpace(m[0]) {
		return false
	}
	if yearBracket.MatchString(m[1]) && m[2] == "" && c.Year == 0 {
		return false
	}
	c.IssueNumber, c.IssueEnd = trimZeros(m[1]), trimZeros(m[2])
	return true
}

func formatKey(word string) string {
	switch strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(word)) {
	case "hardcover":
		return "hc"
	case "graphicnovel":
		return "gn"
	case "oneshot":
		return "one-shot"
	default:
		return strings.ToLower(word)
	}
}

// trimZeros drops leading zeros of the integer part: "007" is "7", "000" is "0", "-01" is "-1", "007.5" is "7.5".
func trimZeros(s string) string {
	if s == "½" {
		return "0.5"
	}
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	i := 0
	for i < len(s)-1 && s[i] == '0' && s[i+1] >= '0' && s[i+1] <= '9' {
		i++
	}
	return sign + s[i:]
}
