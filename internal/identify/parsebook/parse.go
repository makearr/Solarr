// Package parsebook reads author, title, year, formats, bitrate, abridgement and ISBN/ASIN from book release names, using Readarr's patterns; whether a release is the wanted book is decided by Names.
package parsebook

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/edition"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Info is what one name says.
type Info struct {
	Author string
	Title  string
	// Titles are every reading of the name's title, best first: "Series 03 - Title" offers "Title" and the whole.
	Titles []string
	Year   int
	// Formats are the file formats the name claims, lower case ("epub", "m4b"); a file's own extension comes first.
	Formats     []string
	BitrateKbps int
	Abridged    bool
	Unabridged  bool
	Retail      bool
	// Version is 2 and up for a PROPER, REPACK or v2.
	Version      int
	ReleaseGroup string
	ISBN, ASIN   string
	// TitleUnbacked: Title is what the file's own metadata says and no reading of the name agrees, so a match by it alone is not trusted.
	TitleUnbacked bool
	// EmbeddedISBN: ISBN came from the file's own metadata, not from its name, so it is checked against the name before it is trusted.
	EmbeddedISBN bool
	// NameTitles are the name's own readings, kept when TitleUnbacked: a found book one of them calls by name is backed.
	NameTitles []string
	// RuntimeMs is how long the audio files play together, zero when unknown; RuntimePartial: they are one disc of a set.
	RuntimeMs      int64
	RuntimePartial bool
	// Language is the edition the name or the file's metadata says it is in (ISO 639-1); empty when neither says.
	Language string
}

// EbookFormats are the ebook file formats, Readarr's and Calibre's common ones.
var EbookFormats = []string{"epub", "epub3", "cbz", "azw3", "azw", "kfx", "mobi", "pdf", "cbr", "fb2", "djvu", "lit", "pdb", "pml", "rtf", "txt", "html", "htm", "docx"}

// AudioFormats are the audiobook file formats.
var AudioFormats = []string{"m4b", "m4a", "mp3", "aac", "flac", "ogg", "opus", "wma", "mp4", "wav"}

var (
	yearPattern    = regexp.MustCompile(`(?:^|[^0-9])((?:1[5-9]|20)[0-9]{2})(?:[^0-9]|$)`)
	bitratePattern = regexp.MustCompile(`(?i)\b([0-9]{2,3})\s?k(?:bps|b/s|bit)?\b`)
	// postedFileEnd is the volume and extension a posted file adds to the release's name.
	postedFileEnd = regexp.MustCompile(`(?i)(?:\.(?:part\d+|vol\d+\+\d+))?\.(?:rar|par2|nfo|sfv|r\d\d|zip|nzb)$`)
	asinPattern   = regexp.MustCompile(`\b(B0[0-9A-Z]{8})\b`)
	// bracketedASIN is an older book's ASIN, which is its ISBN-10, named in brackets as an audiobook folder does.
	bracketedASIN    = regexp.MustCompile(`\[([0-9]{9}[0-9X])\]`)
	bracketPattern   = regexp.MustCompile(`[\[(\{][^\])\}]*[\])\}]`)
	groupPattern     = regexp.MustCompile(`-([A-Za-z0-9]{2,15})$`)
	numberingPattern = regexp.MustCompile(`(?i)^(?:(?:book|vol(?:ume)?|part|no)\.?\s*)?[0-9]{1,3}(?:\.[0-9])?\s*(?:[-.:)]\s*|\s+)`)
	trailingNumber   = regexp.MustCompile(`\s[0-9]{1,3}$`)
	// listNumber is a part that only counts ("01"), punctuatedNumber a name numbered as a list is ("01. Title").
	listNumber       = regexp.MustCompile(`^(?:0[0-9]|[0-9]{1,2})$`)
	punctuatedNumber = regexp.MustCompile(`^[0-9]{1,3}(?:\.[0-9])?\s*[-.)]\s`)
	separatorPattern = regexp.MustCompile(`\s+-\s+|\s*[–—]\s*`)
	// exportDate is the " on 02+04+2013" an Open Library export puts after the author.
	exportDate  = regexp.MustCompile(`\s+on\s+\d{2}\+\d{2}\+\d{4}\b`)
	firstNumber = regexp.MustCompile(`^0{0,2}1$`)
	byPattern   = regexp.MustCompile(`(?i)^(.+?)\s+by\s+(.+)$`)
	formatWord  = regexp.MustCompile(`(?i)\b(epub3|epub|azw3|azw|kfx|mobi|pdf|fb2|djvu|cbz|m4b|m4a|mp3|aac|flac|ogg|opus|wma)\b`)
	noiseWords  = regexp.MustCompile(`(?i)\b(?:(?:hardcover|hardback|paperback|kindle|unknown)\s+edition|unabridged|abridged|retail|ebook|e-book|audiobook|audio\s?book|proper|repack|rerip|` +
		`read\s+by\s+.+|narrated\s+by\s+.+|vbr|cbr|cbz|epub3|epub|azw3|azw|kfx|mobi|pdf|fb2|djvu|pdb|pml|m4b|m4a|mp3|aac|flac|ogg|opus|wma|` +
		`[0-9]{2,3}\s?k(?:bps|b/s)?)\b`)
)

// Parse reads a release name; ok is false when it names no title at all.
func Parse(name string) (Info, bool) {
	info := Info{}
	name = strings.TrimSpace(releasename.Plain(name))
	info.Language = edition.FromName(name)
	if info.Language == "" {
		info.Language = languageOfScene(name)
	}
	if extension := strings.ToLower(strings.TrimPrefix(path.Ext(name), ".")); isFormat(extension) {
		info.Formats = append(info.Formats, extension)
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	if posted := postedFile.FindStringSubmatch(name); posted != nil {
		name = postedFileEnd.ReplaceAllString(posted[1], "")
	}
	if releasename.Hashed(name) {
		return info, false
	}
	if spaced, group, ok := hyphenScene(name); ok {
		info.ReleaseGroup, name = group, spaced
	} else if !strings.Contains(name, " ") && strings.Count(name, ".")+strings.Count(name, "_") >= 2 {
		if group := groupPattern.FindStringSubmatch(name); group != nil {
			info.ReleaseGroup = group[1]
			name = strings.TrimSuffix(name, group[0])
		}
		name = strings.NewReplacer(".", " ", "_", " ").Replace(name)
	}
	info.read(name)
	clean := exportDate.ReplaceAllString(bracketPattern.ReplaceAllString(name, " "), " ")
	clean = noiseWords.ReplaceAllString(clean, " ")
	if _, written := readISBN(clean); written != "" {
		clean = strings.ReplaceAll(clean, written, " ")
	}
	for _, id := range []string{info.ISBN, info.ASIN} {
		if id != "" {
			clean = strings.ReplaceAll(clean, id, " ")
		}
	}
	if info.Year == 0 {
		info.split(clean)
		return info, info.Title != ""
	}
	year := strconv.Itoa(info.Year)
	info.split(strings.Replace(clean, year, " ", 1))
	info.addYearReadings(clean, year)
	return info, info.Title != ""
}

// read takes what the name claims beyond author and title.
func (info *Info) read(name string) {
	for _, word := range formatWord.FindAllString(name, -1) {
		if format := strings.ToLower(word); !slices.Contains(info.Formats, format) {
			info.Formats = append(info.Formats, format)
		}
	}
	if found := yearPattern.FindAllStringSubmatch(name, -1); len(found) > 0 {
		info.Year, _ = strconv.Atoi(found[len(found)-1][1])
	}
	if found := bitratePattern.FindStringSubmatch(name); found != nil {
		info.BitrateKbps, _ = strconv.Atoi(found[1])
	}
	info.ISBN, _ = readISBN(name)
	if found := asinPattern.FindStringSubmatch(name); found != nil {
		info.ASIN = found[1]
	} else if found := bracketedASIN.FindStringSubmatch(name); found != nil {
		info.ASIN = found[1]
	}
	lowered := strings.ToLower(name)
	info.Unabridged = strings.Contains(lowered, "unabridged")
	info.Abridged = !info.Unabridged && strings.Contains(lowered, "abridged")
	info.Retail = strings.Contains(lowered, "retail")
	revision := releasename.ReadRevision(name, releasename.PrintTokens)
	switch {
	case revision.Version > 0:
		info.Version = revision.Version
	case revision.Proper || revision.Repack || revision.Rerip:
		info.Version = 2
	}
}

// split finds author and title in what is left: "Author - Title", "Author - Series 03 - Title", "Title by Author".
func (info *Info) split(clean string) {
	clean = collapse(clean)
	parts := partsOf(clean)
	if len(parts) > 1 && listNumber.MatchString(parts[0]) {
		parts = parts[1:]
	}
	switch {
	case len(parts) == 0:
		return
	case len(parts) == 1:
		if found := byPattern.FindStringSubmatch(parts[0]); found != nil {
			info.Title, info.Author = strings.TrimSpace(found[1]), strings.TrimSpace(found[2])
		} else {
			info.Title = parts[0]
		}
	default:
		info.Author = parts[0]
		info.Title = parts[len(parts)-1]
		if len(parts) > 2 {
			info.Titles = append(info.Titles, strings.Join(parts[1:], " - "))
			// "Title - A Novel" is a title with a subtitle as often as "Series - Title", unless the first part is numbered.
			if !trailingNumber.MatchString(parts[1]) {
				info.Titles = append(info.Titles, parts[1])
			}
		}
		if found := byPattern.FindStringSubmatch(clean); found != nil && len(parts) == 2 && strings.Contains(parts[1], " by ") {
			info.Title, info.Author = strings.TrimSpace(found[1]), strings.TrimSpace(found[2])
		}
	}
	unnumbered := info.Title
	info.Title = stripNumbering(info.Title)
	info.Titles = append([]string{info.Title}, info.Titles...)
	if unnumbered != info.Title {
		// "9 from the Nine Worlds" starts like a numbered file but is the title.
		info.Titles = append(info.Titles, unnumbered)
	}
	if before, _, found := strings.Cut(info.Title, ":"); found && strings.TrimSpace(before) != "" {
		info.Titles = append(info.Titles, strings.TrimSpace(before))
	}
}

// partsOf are what the dashes of a name separate.
func partsOf(clean string) []string {
	var parts []string
	for _, part := range separatorPattern.Split(collapse(clean), -1) {
		if part = strings.Trim(collapse(part), " -.,:;"); part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// addYearReadings is for a title that is a year or starts with one: "1984" alone is the title and no year at all, "Author -
// 1984" may be either, and "2001 A Lantern" keeps the whole beside "A Lantern".
func (info *Info) addYearReadings(clean, year string) {
	parts := partsOf(clean)
	if len(parts) == 0 {
		return
	}
	last := parts[len(parts)-1]
	switch author, named := strings.CutPrefix(last, year+" by "); {
	case len(parts) == 1 && (last == year || named):
		info.Title, info.Titles, info.Year = year, []string{year}, 0
		if named {
			info.Author = author
		}
	case len(parts) == 2 && slices.Contains(parts, year):
		info.Titles = append(info.Titles, year)
	case strings.HasPrefix(last, year+" "+info.Title):
		info.Titles = append(info.Titles, year+" "+info.Title)
	}
}

// readAsYearTitle takes the reading "Author - 1984" when a folder names that author: the outermost one, or one above a
// folder named by the year. A nearer folder of that name is the title's own ("Author/Title/Title - 1984").
func (info *Info) readAsYearTitle(folder string) {
	if info.Author != "" || info.Year == 0 || !slices.Contains(info.Titles, strconv.Itoa(info.Year)) {
		return
	}
	year, yearFolder := strconv.Itoa(info.Year), false
	for ; folder != "." && folder != "/"; folder = path.Dir(folder) {
		name := path.Base(folder)
		yearFolder = yearFolder || strings.HasPrefix(name, year)
		if CleanTitle(name) == CleanTitle(info.Title) && (yearFolder || path.Dir(folder) == ".") {
			info.Author, info.Title, info.Year = info.Title, year, 0
			info.Titles = []string{info.Title}
			return
		}
	}
}

// ParsePath reads a library file's path. A book file names itself ("Author - Title.epub"); an audiobook's files are
// chapters, so byFolder reads the book from its folder and the author from the one above ("Author/Title (2001)/01.mp3").
func ParsePath(relPath string, byFolder bool) (Info, bool) {
	base := path.Base(relPath)
	extension := strings.ToLower(strings.TrimPrefix(path.Ext(base), "."))
	folder := path.Dir(relPath)
	var info Info
	var ok bool
	// A folder with none above it that only sorts files names neither the book nor its author.
	if path.Dir(folder) == "." && folder != "." && releasename.FolderSaysNothing(folder) {
		folder, byFolder = ".", false
	}
	// A lone "01.epub" under "Author/Title/" says nothing itself; a higher number there may be a series's other book.
	byFolder = byFolder || (firstNumber.MatchString(strings.TrimSuffix(base, path.Ext(base))) && path.Dir(folder) != ".")
	named := strings.TrimSuffix(base, path.Ext(base))
	if byFolder && folder != "." {
		// A set ripped disc by disc keeps the book's name above the "CD1" folders.
		for isDiscFolder(path.Base(folder)) && path.Dir(folder) != "." {
			folder = path.Dir(folder)
		}
		named = path.Base(folder)
		info, ok = Parse(named)
		folder = path.Dir(folder)
		if isFormat(extension) {
			info.Formats = append([]string{extension}, slices.DeleteFunc(info.Formats, func(format string) bool { return format == extension })...)
		}
	} else {
		info, ok = Parse(base)
	}
	if !ok {
		return info, false
	}
	info.readAsYearTitle(folder)
	if info.Language == "" {
		info.Language = edition.FromName(relPath)
	}
	if !byFolder && info.Author != "" && folder != "." && folderNamesTheTitleNotTheAuthor(folder, info) {
		// Calibre's "Author/Title (12)/Title - Author.epub": the folders name the author, so the parts are exchanged.
		info.Title, info.Author = info.Author, info.Title
		info.Titles = []string{info.Title}
	}
	if byFolder && info.Author != "" && folder != "." {
		// "Author/Title - Subtitle": the folder above names the author, so the first part is a reading of the title.
		if parent, found := Parse(path.Base(folder)); found && CleanTitle(parent.Title) != CleanTitle(info.Author) {
			first := info.Author
			info.Titles = append([]string{first, first + " - " + info.Title}, info.Titles...)
			info.Title, info.Author = first, parent.Title
		}
	}
	if info.Author == "" && folder != "." {
		author := path.Base(folder)
		// "Author/Series/Title": a folder above a numbered book names the series, the one above that the author.
		if parent := path.Base(path.Dir(folder)); parent != "." && parent != "/" && (punctuatedNumber.MatchString(named) || numberingPattern.MatchString(info.Titles[0]+" ")) {
			author = parent
		}
		if parsed, found := Parse(author); found {
			info.Author = parsed.Title
		}
	}
	return info, true
}

// folderNamesTheTitleNotTheAuthor is true when the folder two levels up reads as info's title: the file name was
// written "Title - Author" under Calibre's "Author/Title (id)/", so the author folder sits in the title slot.
func folderNamesTheTitleNotTheAuthor(folder string, info Info) bool {
	outer := path.Dir(folder)
	if outer == "." || outer == "/" {
		return false
	}
	parsed, found := Parse(path.Base(outer))
	return found && CleanTitle(parsed.Title) == CleanTitle(info.Title)
}

// isDiscFolder says a folder is one disc of a set; a "Volume 2" or "BD 2" folder may be a book of its own.
func isDiscFolder(name string) bool {
	medium, _, ok := releasename.DiscFolder(name)
	return ok && (medium == "cd" || medium == "disc" || medium == "disk")
}

func isFormat(extension string) bool {
	return slices.Contains(EbookFormats, extension) || slices.Contains(AudioFormats, extension)
}

func stripNumbering(title string) string {
	stripped := strings.TrimSpace(numberingPattern.ReplaceAllString(title, ""))
	if stripped == "" {
		return strings.TrimSpace(title)
	}
	return stripped
}

func collapse(text string) string { return strings.Join(strings.Fields(text), " ") }

// CleanTitle is a title's words, lower case, without punctuation, accents folded, "&" as "and": what two spellings of one
// title share.
func CleanTitle(title string) string { return titlekey.Fold(title, titlekey.WordsNoArticle) }
