package parsebook

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// The ways a release that names a book is not that book.
const (
	// NotBookPack holds several books.
	NotBookPack = "pack"
	// NotBookFragment is one disc, part, chapter or file of a recording or a post.
	NotBookFragment = "fragment"
	// NotBookVideo is a film or an episode.
	NotBookVideo = "video"
	// NotBookCompanion is a book about the book: an encyclopedia, a biography, its secrets.
	NotBookCompanion = "companion"
	// NotBookAdaptation is the book redrawn as a comic.
	NotBookAdaptation = "adaptation"
)

var (
	// packRe is a name that counts or collects its books (Bindery's multi-book rules, ATTRIBUTION.md).
	packRe = regexp.MustCompile(`(?i)\b(?:books?|vols?|volumes?|b(?:a|ä)nde?)\.?\s*\d{1,2}\s*(?:[-+&]|to|thru|through|and)\s*(?:books?\s*)?\d{1,2}\b` +
		`|\b\d{1,2}\s*(?:books?|vol(?:ume)?s?)\s+(?:set|collection|bundle|pack|omnibus)\b` +
		`|\bbox(?:ed)?[ -]?set\b|\bomnibus\b|\bsammelband\b` +
		`|\bcomplete\s+(?:[\pL']+\s+){0,3}?(?:series|collection|saga)\b` +
		`|[(\[]\s*0*(?:[2-9]|[1-9]\d{1,2})\s*(?:e-?books?|books?|novels?|volumes?|titles?)\s*[)\]]` +
		`|\b(?:e-?)?books\s+collection\b|\b(?:book|series|collection|saga)\s+pack\b|\b(?:series|saga)\s+e-?books\b` +
		`|\b(?:duology|tetralogy|quadrilogy|pentalogy|hexalogy)\b`)
	// foreignPackRe is a collected set said in other languages or counted in them; read on the folded words.
	foreignPackRe = regexp.MustCompile(`\b(?:(?:coleccion|colecao|colectie|collection|collezione|collana|serie|saga|obra|opera|reeks) (?:completa|complete|completo)` +
		`|(?:complete|komplette) (?:reeks|reihe|sammlung|serie)|gesamtausgabe|gesamtwerk|sammelbox|obras completas|oeuvres completes|opere complete` +
		`|tutti i (?:libri|romanzi)|todos los libros|todos os livros|alle (?:\d{1,2} )?(?:bande|teile|delen|boeken)|toute la serie|verzameld werk|raccolta|cofanetto|l? ?integrale` +
		`|0?(?:[2-9]|[1-9]\d) (?:tomos|tomes|libros|livres|libri|bande|boeken|delen|livros|volumenes|volumi|romanzi))\b`)
	// companionRe is a book about a book whatever title follows.
	companionRe = regexp.MustCompile(`\b(?:encyclopa?edia|enciclopedia|encyclopedie|enzyklopadie|concordance|companion|lexikon|(?:biography|biografie|biographie|biografia) (?:of|de|di|da|von|van))\b`) //nolint:misspell // words of other languages
	// aboutWords before "<title>" make it a book about that one.
	aboutWords = []string{"secrets of", "science of", "philosophy of", "making of", "art of", "world of", "wisdom of", "guide to", "road to",
		"geheimnisse von", "secretos de", "secrets de", "segreti di", "geheimen van", "segredos de"} //nolint:misspell // words of other languages
	adaptedWords = []string{"the graphic novel", "graphic novel adaptation", "comic adaptation", "manga adaptation", "the comic book"}
	// fieldEndRe ends a title at a spaced dash, a bracket, and before "by Author".
	fieldEndRe = regexp.MustCompile(`(?i)\s+-\s+|[\[\]()]|\s*[\x{2013}\x{2014};]\s*|\sby\s`)
	// bracketRangeRe is a series in brackets with the numbers it spans ("[Title of the Series 01-03]").
	bracketRangeRe = regexp.MustCompile(`[\[(][^\])]*\pL[^\])]*?\s0?(\d{1,2})\s*-\s*0?(\d{1,2})\s*[\])]`)
	// rangeRe is a bare range, read only where it follows "series" or the title.
	rangeRe     = regexp.MustCompile(`\b0?(\d{1,2})\s*-\s*0?(\d{1,2})\b`)
	trilogyRe   = regexp.MustCompile(`(?i)\btrilogy\b\W*$|\btrilogy\b\s*(?:[(\[]|-\s*(?:epub|mobi|azw3|m4b|mp3))`)
	partOfRe    = regexp.MustCompile(`(?i)\b(?:part|pt|disc|disk|cd)\s*0*\d{1,3}\s*(?:of|von)\s*0*([2-9]|[1-9]\d{1,2})\b`)
	oneDiscRe   = regexp.MustCompile(`(?i)\b(?:disc|disk|cd|track|chapter)\s*0*[1-9]\d{0,2}\b(?:\s*[-+&]\s*(?:cd|disc|disk)?\s*\d+)?`)
	postFileRe  = regexp.MustCompile(`(?i)\.part\d+\.rar\b|\.par2\b|\.vol\d+\+\d+\b|\.r\d\d\b`)
	videoMarkRe = regexp.MustCompile(`(?i)\b(?:2160p|1080[pi]|720p|480p|x26[45]|h[ .]?26[45]|hevc|xvid|blu-?ray|bdrip|brrip|dvdrip|web-?dl|web-?rip|hdtv|s\d{1,2}e\d{1,3})\b`)
	wholeSetRe  = regexp.MustCompile(`(?i)\b(?:complete|all (?:parts|discs|cds|chapters))\b`)
)

// NotTheBook says why a release naming one of titles is not that book alone, empty when nothing says so. What a title
// itself says ("The Omnibus", "Chapter 27") never counts against it.
func NotTheBook(name string, titles []string, authors ...string) string {
	name = releasename.Plain(name)
	spaced := dotsToSpaces(name)
	asked := make([]string, 0, len(titles))
	for _, title := range titles {
		asked = append(asked, " "+CleanTitle(title)+" ")
	}
	unasked := func(found string) bool {
		found = " " + CleanTitle(found) + " "
		return !slices.ContainsFunc(asked, func(title string) bool { return strings.Contains(title, found) })
	}
	anyUnasked := func(re *regexp.Regexp, in string) bool { return slices.ContainsFunc(re.FindAllString(in, -1), unasked) }
	switch {
	case anyUnasked(videoMarkRe, spaced):
		return NotBookVideo
	case anyUnasked(postFileRe, name), !wholeSetRe.MatchString(spaced) && anyUnasked(partOfRe, spaced):
		return NotBookFragment
	case anyUnasked(packRe, spaced), holdsRange(spaced, titles, unasked), listsTitles(spaced, titles):
		return NotBookPack
	}
	words := " " + titlekey.Fold(spaced, titlekey.Words) + " "
	switch {
	case anyUnasked(foreignPackRe, words), bundlesChronicles(spaced, titles, authors):
		return NotBookPack
	case anyUnasked(companionRe, words), saysAbout(words, asked, authors, unasked):
		return NotBookCompanion
	case slices.ContainsFunc(adaptedWords, func(said string) bool { return strings.Contains(words, " "+said+" ") && unasked(said) }):
		return NotBookAdaptation
	case wholeSetRe.MatchString(spaced):
		return ""
	}
	for _, found := range oneDiscRe.FindAllString(spaced, -1) {
		// "CD 1-8" is the whole set.
		if !strings.ContainsAny(found, "-+&") && unasked(found) {
			return NotBookFragment
		}
	}
	return ""
}

// saysAbout finds "the secrets of Title", and "the secrets of Author's Title", where the title itself is not so called.
func saysAbout(words string, asked, authors []string, unasked func(string) bool) bool {
	owners := []string{"", "the "}
	for _, author := range authors {
		parts := strings.Fields(CleanTitle(author))
		if len(parts) > 0 {
			for _, owner := range []string{strings.Join(parts, " "), parts[len(parts)-1]} {
				owners = append(owners, owner+"s ", owner+"s the ")
			}
		}
	}
	return slices.ContainsFunc(asked, func(title string) bool {
		bare := strings.TrimSpace(title)
		return bare != "" && slices.ContainsFunc(aboutWords, func(about string) bool {
			return unasked(about+" "+bare) && slices.ContainsFunc(owners, func(owner string) bool {
				return strings.Contains(words, " "+about+" "+owner+bare+" ")
			})
		})
	})
}

// bundlesChronicles finds "Title Chronicles" as the whole of what a name offers: with a number, or with the book named
// beside it, it is the series a single book is annotated with.
func bundlesChronicles(name string, titles, authors []string) bool {
	own := func(field string) bool {
		return slices.ContainsFunc(titles, func(title string) bool { return CleanTitle(field) == CleanTitle(title) })
	}
	var writers []string
	for _, author := range authors {
		writers = append(writers, strings.Fields(CleanTitle(author))...)
	}
	// A scene name ends in its group.
	if found := groupPattern.FindStringIndex(name); found != nil && !strings.Contains(name, " - ") {
		name = name[:found[0]]
	}
	bundle := false
	for _, field := range fieldEndRe.Split(noiseWords.ReplaceAllString(name, " "), -1) {
		if own(field) {
			return false
		}
		words := strings.Fields(CleanTitle(field))
		words = slices.DeleteFunc(words, func(word string) bool { return slices.Contains(writers, word) })
		for len(words) > 0 && (words[len(words)-1] == "complete" || words[len(words)-1] == "collection") {
			words = words[:len(words)-1]
		}
		if len(words) > 1 && words[len(words)-1] == "chronicles" {
			bundle = bundle || !slices.ContainsFunc(titles, func(title string) bool { return strings.Contains(" "+CleanTitle(title)+" ", " chronicles ") })
		}
	}
	return bundle
}

// holdsRange finds a rising range of books after "series", in a bracketed series or straight after the title, and a
// trilogy named for the title.
func holdsRange(name string, titles []string, unasked func(string) bool) bool {
	rising := func(found []string) bool {
		low, _ := strconv.Atoi(found[1])
		high, _ := strconv.Atoi(found[2])
		return low > 0 && low < high && unasked(found[0])
	}
	for _, found := range bracketRangeRe.FindAllStringSubmatch(name, -1) {
		if rising(found) {
			return true
		}
	}
	titleEnds := func(before string) bool {
		before = " " + CleanTitle(before) + " "
		return slices.ContainsFunc(titles, func(title string) bool {
			return slices.ContainsFunc(titleForms(title), func(form string) bool { return form != "" && strings.HasSuffix(before, " "+form+" ") })
		})
	}
	for _, at := range rangeRe.FindAllStringSubmatchIndex(name, -1) {
		found := []string{name[at[0]:at[1]], name[at[2]:at[3]], name[at[4]:at[5]]}
		before := strings.TrimRight(name[:at[0]], " -:([")
		words := strings.Fields(CleanTitle(before))
		if rising(found) && (len(words) > 0 && words[len(words)-1] == "series" || found[1] == "1" && titleEnds(before)) {
			return true
		}
	}
	if at := trilogyRe.FindStringIndex(name); at != nil && unasked("trilogy") && titleEnds(strings.TrimRight(name[:at[0]], " -:")) {
		return true
	}
	return false
}

// listsTitles finds the title as one entry of a list ("A; B; Title").
func listsTitles(name string, titles []string) bool {
	entries := strings.Split(name, ";")
	if len(entries) < 3 {
		return false
	}
	for i, entry := range entries {
		words := " " + CleanTitle(entry) + " "
		for _, title := range titles {
			form := CleanTitle(title)
			if form == "" {
				continue
			}
			starts, ends := strings.HasPrefix(words, " "+form+" "), strings.HasSuffix(words, " "+form+" ")
			if i > 0 && starts || i < len(entries)-1 && ends {
				return true
			}
		}
	}
	return false
}
