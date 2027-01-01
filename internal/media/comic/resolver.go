package comic

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/comicinfo"
	"github.com/makearr/Solarr/internal/identify/edition"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
	"github.com/makearr/Solarr/internal/platform/language"
)

// Evidence is what a file, its folders and its embedded metadata say about its series.
type Evidence struct {
	// IDs are the series ids the file's metadata names, by provider key.
	IDs map[string]string
	// Series and Year are the series the evidence names; Publisher narrows a title shared by several.
	Series, Publisher string
	// Imprint is ComicInfo's, and house is what Publisher and Imprint are also known as.
	Imprint string
	// Named are the folder and bracket words that may be the publisher, read only where the file names none.
	Named []string
	house house
	Year  int
	// Localized is the series' name in another language, as the file's metadata says it.
	Localized string
	// SeriesWithYear is the series name read with its year-like last word, when Year came from that word.
	SeriesWithYear string
	// Language is the edition the file says it is in (ISO 639-1), from its ComicInfo or its names.
	Language string
	// Numbers are the whole issue numbers the batch's files carry.
	Numbers []int
	// Shape says the names are of a single issue or of a collected book, "" where they say neither.
	Shape string
	// Files is how many files of the batch share this evidence, to weigh against a series' issue count.
	Files int
}

// EvidenceOf draws the series evidence from the strongest source a file has: its embedded ids, its embedded series name,
// then the names of its file, its folder and its parent folder (Kapowarr's order).
func EvidenceOf(info *comicinfo.Info, claims ...parsecomic.Claim) Evidence {
	ev := Evidence{IDs: map[string]string{}}
	if info != nil {
		for _, id := range info.IDs {
			switch id.Source {
			case comicinfo.IDComicVineSeries:
				ev.IDs[ProviderComicVine] = id.Value
			case comicinfo.IDMetronSeries:
				ev.IDs[ProviderMetron] = id.Value
			case comicinfo.IDAniListManga:
				ev.IDs[ProviderAniListManga] = id.Value
			case comicinfo.IDMALManga:
				ev.IDs[ProviderMAL] = id.Value
			case comicinfo.IDMangaDex:
				ev.IDs[ProviderMangaDex] = id.Value
			}
		}
		ev.Series, ev.Publisher, ev.Year = info.Series, info.Publisher, firstInt(info.Volume, info.Year)
		ev.Imprint = info.Imprint
		ev.Language, ev.Localized = info.Language, info.LocalizedSeries
		if ev.Year < 1900 {
			ev.Year = info.Year
		}
	}
	// An issue's year is its cover's; a volume folder's is the series', which is what tells runs apart.
	if ev.Year == 0 {
		if at := slices.IndexFunc(claims, func(c parsecomic.Claim) bool { return c.Year != 0 && c.IssueNumber == "" && c.Volume > 0 }); at >= 0 {
			ev.Year = claims[at].Year
		}
	}
	for _, claim := range claims {
		if ev.Series == "" && namesASeries(claim.Series) {
			ev.Series = claim.Series
			if ev.Year == 0 || ev.Year == claim.Year {
				ev.SeriesWithYear = claim.SeriesWithYear
			}
		}
		if ev.Year == 0 {
			ev.Year = claim.Year
		}
		if ev.Publisher == "" {
			ev.Publisher = claim.Publisher
		}
		if ev.Language == "" {
			ev.Language = claim.Language
		}
		if claim.Group != "" {
			ev.Named = append(ev.Named, claim.Group)
		}
	}
	ev.Shape = claimedShape(claims)
	return ev
}

// namesASeries says a claimed series has a letter in it: a bare issue number ("001") is the file's number, and a volume
// folder ("Volume 01") is no title, so the folder above it names the series.
func namesASeries(series string) bool {
	return !volumeWord.MatchString(series) && strings.ContainsFunc(titleKey(series), unicode.IsLetter)
}

var volumeWord = regexp.MustCompile(`(?i)^\s*(?:vol(?:ume)?\.?|book|tome|v)\s*\d+(?:\s*\((?:19|20)\d\d\))?\s*$`)

// Categories is what a resolver needs of the libraries.
type Categories interface {
	Category(id int64) (settings.Category, bool)
	ProfileFor(category settings.Category, fallback int64) int64
}

// Resolver finds the series a file belongs to: a held one by id or by title, else the one a provider names with
// enough confidence to add; anything less becomes candidates for a person to choose from.
type Resolver struct {
	Service          Service
	Logger           *slog.Logger
	Categories       Categories
	DefaultProfileID int64
	Locks            *keyedlock.Locks
	// Enrich asks a created work's slow providers afterwards; nil asks none.
	Enrich func(ctx context.Context, workID int64)
	// Threshold is import.auto_commit_confidence; nil takes its default.
	Threshold func() float64
	// Languages are the editions the library prefers, best first (ISO 639-1); nil prefers none.
	Languages func(categoryID int64) []string
	// Lists say what a name the library does not hold stands for; nil knows nothing.
	Lists works.ListedLookup
	// Searched, when set, answers a title already searched; nil has each match batch keep its own.
	Searched *SearchMemo
	// Named keeps what IDENTIFY read of a series it names for ENSURE; nil keeps nothing.
	Named *works.PendingAdds[NamedSeries]
}

var _ batch.WorkAdder = Resolver{}

// NamedSeries is what the resolver read of a series it will add: every id known and the hint that finds it.
type NamedSeries struct {
	ids  map[string]string
	hint Hint
}

// NewNamedSeries is the store a Resolver keeps what it read of the series it will add in.
func NewNamedSeries() *works.PendingAdds[NamedSeries] { return works.NewPendingAdds[NamedSeries]() }

// SearchMemo keeps provider searches, so units of one unidentified series cost one search: answers for a while, a
// silence until its source may be asked again. The zero value keeps everything, for one match batch.
type SearchMemo struct {
	// Clock ages the answers; nil never does.
	Clock   clock.Clock
	mu      sync.Mutex
	answers map[string]searchAnswer
}

type searchAnswer struct {
	found []Candidate
	err   error
	until time.Time
}

const (
	searchKeptFor = 10 * time.Minute
	// failureKeptFor holds a failure whose source named no time.
	failureKeptFor = time.Minute
	searchesKept   = 1000
)

func (m *SearchMemo) recall(key string) (searchAnswer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	answer, seen := m.answers[key]
	if seen && m.Clock != nil && !m.Clock.Now().Before(answer.until) {
		return searchAnswer{}, false
	}
	return answer, seen
}

func (m *SearchMemo) keep(key string, answer searchAnswer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Clock != nil {
		now := m.Clock.Now()
		answer.until = now.Add(searchKeptFor)
		if answer.err != nil {
			answer.until = now.Add(failureKeptFor)
			if silence, silent := httpx.SilentUntil(answer.err); silent && silence.Until.After(now) {
				answer.until = silence.Until
			}
		}
	}
	if m.answers == nil || len(m.answers) >= searchesKept {
		m.answers = map[string]searchAnswer{}
	}
	m.answers[key] = answer
}

func (r Resolver) search(ctx context.Context, categoryID int64, title string) ([]Candidate, error) {
	if r.Searched == nil {
		return r.Service.Search(ctx, categoryID, title, 0)
	}
	key := strconv.FormatInt(categoryID, 10) + "|" + titleKey(title)
	if answer, seen := r.Searched.recall(key); seen {
		// A kept failure is this unit's silence too.
		httpx.Heed(ctx, answer.err)
		return answer.found, answer.err
	}
	found, err := r.Service.Search(ctx, categoryID, title, 0)
	httpx.Heed(ctx, err)
	// A call its own caller gave up on says nothing of the source.
	if ctx.Err() == nil {
		r.Searched.keep(key, searchAnswer{found: found, err: err})
	}
	return found, err
}

// Confidence of a provider's single title match: the title alone is the threshold's floor, a year or publisher that agrees
// lifts it, and a title that two series share lowers it below.
const (
	titleOnlyConfidence = 0.90
	yearAgreesBonus     = 0.06
	publisherBonus      = 0.03
	ambiguousPenalty    = 0.25
	// foreignPenalty lowers a pick in a language the file and the library do not want below the threshold, so it is reviewed.
	foreignPenalty = 0.25
)

// Resolve answers the series of the evidence: 0 when it could not be placed, in which case the candidates say what was
// considered; answered is false when a provider failed, so nothing is known of the series.
func (r Resolver) Resolve(ctx context.Context, categoryID int64, ev Evidence) (workID int64, external *model.ExternalID, candidates []model.Identification, answered bool) {
	if r.Locks != nil {
		defer r.Locks.Lock(strconv.FormatInt(categoryID, 10) + "|" + titleKey(ev.Series) + "|" + idsKey(ev.IDs))()
	}
	if id, held := r.Service.WorkByIDs(ctx, ev.IDs); held {
		return id, nil, nil, true
	}
	if len(ev.IDs) > 0 {
		if id, named := r.seriesByIDs(ctx, ev.IDs, Hint{Title: ev.Series, Year: ev.Year}, 1); id != 0 || named != nil {
			return id, named, nil, true
		}
	}
	if titleKey(ev.Series) == "" {
		return 0, nil, nil, true
	}
	if id, held := r.inLibrary(ctx, categoryID, ev); held {
		return id, nil, nil, true
	}
	ev = r.yearInName(ctx, categoryID, ev)
	found, err := r.search(ctx, categoryID, ev.Series)
	if err != nil {
		r.warn("search", ev.Series, err)
		return 0, nil, nil, false
	}
	found = r.listed(ctx, categoryID, ev, found)
	var preferred []string
	if r.Languages != nil {
		preferred = r.Languages(categoryID)
	}
	found, ev = r.withHouses(ctx, found, ev)
	picked, confidence, ok := pick(found, ev, preferred)
	if ok && model.AcceptsFolderMatch(confidence, r.Threshold) {
		if id, named := r.seriesByIDs(ctx, picked.IDs, Hint{Title: picked.Title, Year: picked.Year}, confidence); id != 0 || named != nil {
			return id, named, nil, true
		}
	}
	return 0, nil, fitted(found, ev, preferred), true
}

// inLibrary finds the held series whose title or alias is the evidence's, with a year that agrees; two held series of one
// title and no year to tell them apart are not guessed between.
func (r Resolver) inLibrary(ctx context.Context, categoryID int64, ev Evidence) (int64, bool) {
	if ev.Localized != "" && !sameName(ev.Localized, ev.Series) {
		other := ev
		other.Series, other.Localized = ev.Localized, ""
		if id, held := r.inLibrary(ctx, categoryID, other); held {
			return id, true
		}
		ev.Localized = ""
	}
	if ev.SeriesWithYear != "" {
		full := ev
		full.Series, full.Year, full.SeriesWithYear = ev.SeriesWithYear, 0, ""
		if id, held := r.inLibrary(ctx, categoryID, full); held {
			return id, true
		}
	}
	titles, err := r.Service.Reader.TitlesMatching(ctx, MediaType, categoryID, titleKey, []string{titleKey(ev.Series)})
	if err != nil {
		r.warn("titles", ev.Series, err)
		return 0, false
	}
	var matches []int64
	for _, held := range titles {
		if sameName(held.Title, ev.Series) && yearsAgree(ev.Year, int(held.Year)) && !slices.Contains(matches, held.WorkID) {
			matches = append(matches, held.WorkID)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	if len(matches) > 1 {
		return 0, false
	}
	return works.FuzzyHeld(ctx, r.Service.Reader, MediaType, categoryID, []string{ev.Series}, func(held library.SeriesTitle) bool {
		return yearsAgree(ev.Year, int(held.Year))
	})
}

// idsKey tells evidence of one series from another's by the ids it names.
func idsKey(ids map[string]string) string {
	var key strings.Builder
	for _, provider := range seriesProviders {
		if id := ids[provider]; id != "" {
			key.WriteString(provider + ":" + id + " ")
		}
	}
	return key.String()
}

// yearInName reads a year-like last word as part of the series' name where a library or a provider knows a series
// called so ("Title 2077").
func (r Resolver) yearInName(ctx context.Context, categoryID int64, ev Evidence) Evidence {
	if ev.SeriesWithYear == "" {
		return ev
	}
	full := ev
	full.Series, full.Year, full.SeriesWithYear = ev.SeriesWithYear, 0, ""
	found, err := r.search(ctx, categoryID, full.Series)
	if err != nil || !slices.ContainsFunc(found, func(c Candidate) bool { return c.goesBy(full.Series) }) {
		return ev
	}
	return full
}

// yearsAgree: a series that began a year either side of the named year is the same run (cover and store dates differ).
func yearsAgree(wanted, held int) bool {
	return wanted == 0 || held == 0 || wanted-held <= 1 && held-wanted <= 1
}

// pick chooses the one candidate the evidence names and says how sure that is.
func pick(found []Candidate, ev Evidence, preferred []string) (Candidate, float64, bool) {
	var same []Candidate
	for _, candidate := range found {
		if candidate.goesBy(ev.Series) && yearsAgree(ev.Year, candidate.Year) {
			same = append(same, candidate)
		}
	}
	// A series of the title that cannot hold the file falls away where another can.
	capable := slices.DeleteFunc(slices.Clone(same), func(c Candidate) bool { return !canHold(c, ev) })
	if len(capable) > 0 {
		same = capable
	} else if best, ok := pickByIssue(found, ev, preferred); ok {
		confidence := titleOnlyConfidence
		if ev.publisherAgrees(best) {
			confidence += publisherBonus
		}
		return best, confidence, true
	}
	if len(same) == 0 {
		return pickOnlyRun(found, ev, preferred)
	}
	if widened, found := pickBeyondForeignYear(found, same, ev, preferred); found {
		return widened, widenedConfidence(widened, ev), true
	}
	same = byShape(byPublisher(same, ev), ev)
	same = edition.Narrow(same, func(c Candidate) string { return c.Language }, ev.Language, preferred)
	same = edition.ExactSpelling(same, func(c Candidate) string { return c.Title }, ev.Series)
	best := same[0]
	confidence := titleOnlyConfidence
	if ev.Year != 0 && best.Year != 0 {
		confidence += yearAgreesBonus
	}
	if ev.publisherAgrees(best) {
		confidence += publisherBonus
	}
	if severalRuns(same) {
		confidence -= ambiguousPenalty
	}
	if edition.Foreign(best.Language, ev.Language, preferred) {
		confidence -= foreignPenalty
	}
	// A finished run too short for the number is not the one, where a running one may only be listed behind.
	if best.End > 0 && !canHold(best, ev) {
		confidence -= ambiguousPenalty
	}
	return best, confidence, true
}

// canHold says the series can hold the file: begun by the year it names, and long enough for its issue numbers.
func canHold(c Candidate, ev Evidence) bool {
	if ev.Year > 0 && c.Year > ev.Year {
		return false
	}
	return len(ev.Numbers) == 0 || reach(c) == 0 || numbersFit(ev.Numbers, reach(c))
}

// reach is the highest issue number a series can be taken to have.
func reach(c Candidate) int { return firstInt(c.Count, c.Entries) }

// Issues a year a series can put out: weeklies at most, and one that stopped being quarterly is another run's number.
const (
	mostIssuesAYear  = 52
	leastIssuesAYear = 4
)

// issueOfRun says the named year reads as the issue's: a run begun years before it that had reached the number by then.
func issueOfRun(c Candidate, ev Evidence) bool {
	if ev.Year == 0 || c.Year == 0 || len(ev.Numbers) == 0 || reach(c) == 0 || c.End > 0 && c.End < ev.Year {
		return false
	}
	span, number := ev.Year-c.Year, slices.Max(ev.Numbers)
	return span > 1 && number >= (span-1)*leastIssuesAYear && number <= (span+1)*mostIssuesAYear && numbersFit(ev.Numbers, reach(c))
}

// pickByIssue is the one run of the title, in a wanted edition, whose issue of that number came out in the named year.
func pickByIssue(found []Candidate, ev Evidence, preferred []string) (Candidate, bool) {
	var runs []Candidate
	for _, candidate := range found {
		if candidate.goesBy(ev.Series) && issueOfRun(candidate, ev) && !edition.Foreign(candidate.Language, ev.Language, preferred) {
			runs = append(runs, candidate)
		}
	}
	runs = byShape(byPublisher(runs, ev), ev)
	if len(runs) == 0 || severalRuns(runs) {
		return Candidate{}, false
	}
	return runs[0], true
}

// severalRuns says the candidates of one title are not all one series: a provider lists two of them, or their years or
// publishers differ. Two providers each naming one are the same series, seen twice.
func severalRuns(same []Candidate) bool {
	ids := map[string]string{}
	for index, candidate := range same {
		named := maps.Clone(candidate.IDs)
		if named == nil {
			named = map[string]string{}
		}
		named[candidate.Provider] = candidate.ID
		for provider, id := range named {
			if held, listed := ids[provider]; listed && held != id {
				return true
			}
			ids[provider] = id
		}
		for _, other := range same[:index] {
			if !yearsAgree(candidate.Year, other.Year) || (candidate.Publisher != "" && other.Publisher != "" && !sameHouse(candidate.published(), other.published())) {
				return true
			}
		}
	}
	return false
}

// pickOnlyRun answers the one series of the written title in a wanted edition when the claimed year fits none of them: a
// folder's year is a hint (a volume number, a store date), so the files' own evidence decides, as for a widened pick.
func pickOnlyRun(found []Candidate, ev Evidence, preferred []string) (Candidate, float64, bool) {
	var titled []Candidate
	for _, candidate := range found {
		if candidate.goesBy(ev.Series) && !edition.Foreign(candidate.Language, ev.Language, preferred) {
			titled = append(titled, candidate)
		}
	}
	titled = edition.ExactSpelling(byShape(byPublisher(titled, ev), ev), func(c Candidate) string { return c.Title }, ev.Series)
	if len(titled) == 0 || severalRuns(titled) {
		return Candidate{}, 0, false
	}
	return titled[0], widenedConfidence(titled[0], ev), true
}

// widenedBase is the confidence of the one series of the wanted edition at another year, below the threshold until the
// files' own evidence corroborates it: the count of files against the series' issues, or two of the lesser signals.
const widenedBase = 0.85

// lesserSignal is what the language the files say, the issue numbers they carry or the publisher each add.
const lesserSignal = 0.03

// pickBeyondForeignYear widens past a claimed year that yields only other-language editions: the year is a hint.
func pickBeyondForeignYear(found, atYear []Candidate, ev Evidence, preferred []string) (Candidate, bool) {
	var sameTitled []Candidate
	for _, candidate := range found {
		if candidate.goesBy(ev.Series) {
			sameTitled = append(sameTitled, candidate)
		}
	}
	return edition.BeyondClaim(atYear, sameTitled, func(c Candidate) string { return c.Language }, func(c Candidate) string { return c.Title }, ev.Series, ev.Language, preferred)
}

func widenedConfidence(c Candidate, ev Evidence) float64 {
	confidence := widenedBase
	if ev.Files > 0 && c.Count >= ev.Files && c.Count <= ev.Files*3/2+2 {
		confidence += yearAgreesBonus
	}
	if ev.Language != "" && language.Code(c.Language) == language.Code(ev.Language) {
		confidence += lesserSignal
	}
	if numbersFit(ev.Numbers, c.Count) {
		confidence += lesserSignal
	}
	if ev.publisherAgrees(c) {
		confidence += lesserSignal
	}
	return confidence
}

// numbersFit says the files carry issue numbers and none lies past the series' last issue (one more for a series that
// counts from zero); a series of unknown length fits nothing.
func numbersFit(numbers []int, count int) bool {
	return len(numbers) > 0 && count > 0 && slices.Max(numbers) <= count+1
}

// yearSuffix is the "(1966)" providers append to tell series of one title apart.
var yearSuffix = regexp.MustCompile(`\s*\((?:19|20)\d\d\)\s*$`)

// listed adds what the alias lists say the series' name stands for: that name's hits, and the name for those it means.
func (r Resolver) listed(ctx context.Context, categoryID int64, ev Evidence, found []Candidate) []Candidate {
	standing := works.ListsSay(ctx, r.Lists, MediaType, categoryID, works.ListedWork, ev.Series)
	// A remembered search answers the same slice to every file.
	found = slices.Clone(found)
	for _, name := range standing.Names() {
		more, err := r.search(ctx, categoryID, name)
		if err != nil {
			r.warn("search", name, err)
		}
		for _, hit := range more {
			if !slices.ContainsFunc(found, func(have Candidate) bool { return have.Provider == hit.Provider && have.ID == hit.ID }) {
				found = append(found, hit)
			}
		}
	}
	var preferred []string
	if r.Languages != nil {
		preferred = r.Languages(categoryID)
	}
	beaten := standing.Mark(len(found), func(i int) works.Candidate {
		ids := maps.Clone(found[i].IDs)
		if ids == nil {
			ids = map[string]string{}
		}
		ids[found[i].Provider] = found[i].ID
		return works.Candidate{IDs: ids, Titles: []string{found[i].Title, yearSuffix.ReplaceAllString(found[i].Title, "")},
			Foreign: len(preferred) > 0 && edition.Foreign(found[i].Stated, ev.Language, preferred)}
	}, func(i int, said string) {
		found[i].Known = append(slices.Clone(found[i].Known), said)
	})
	kept := found[:0]
	for i, candidate := range found {
		if !slices.Contains(beaten, i) {
			kept = append(kept, candidate)
		}
	}
	return kept
}

// goesBy says the series is called so, by its source or by a list.
func (c Candidate) goesBy(series string) bool {
	return sameSeriesTitle(c.Title, series) || slices.ContainsFunc(c.Known, func(known string) bool { return sameName(known, series) })
}

// sameName is sameTitle with a leading article ignored, which file names drop as often as not.
func sameName(a, b string) bool {
	return sameTitle(a, b) || sameTitle(titlekey.Fold(a, titlekey.WordsNoArticle), titlekey.Fold(b, titlekey.WordsNoArticle))
}

// sameSeriesTitle is sameName with the provider's year suffix ignored.
func sameSeriesTitle(candidate, series string) bool {
	return sameName(candidate, series) || sameName(yearSuffix.ReplaceAllString(candidate, ""), series)
}

// scoreOf is how well a candidate fits the evidence, 0 to 1: the title (exactly spelled above folded above a mere
// mention), the language, the year and the issue count against the files.
func scoreOf(c Candidate, ev Evidence, preferred []string) float64 {
	score := 0.3
	switch {
	case sameTitle(c.Title, ev.Series):
		score = 0.8
	case sameName(c.Title, ev.Series) || sameTitle(yearSuffix.ReplaceAllString(c.Title, ""), ev.Series) || len(c.Known) > 0:
		score = 0.75
	case sameSeriesTitle(c.Title, ev.Series):
		score = 0.6
	case titleKey(ev.Series) != "" && strings.Contains(titleKey(c.Title), titleKey(ev.Series)):
		score = 0.4
	}
	switch {
	case edition.Foreign(c.Language, ev.Language, preferred):
		score -= 0.2
	case language.Code(c.Language) != "" && (language.Code(c.Language) == ev.Language || slices.Contains(preferred, language.Code(c.Language))):
		score += 0.05
	}
	if ev.Year > 0 && c.Year > 0 {
		switch {
		case c.Year > ev.Year:
			// Begun after the file came out, so it can hardly hold it.
			score -= 0.3
		case yearsAgree(ev.Year, c.Year):
			score += 0.05
			if ev.Year == c.Year {
				score += 0.05
			}
		case issueOfRun(c, ev):
			score += 0.1
		default:
			// A series of the same title that began years away is another run, which the edition language alone must not outrank.
			score -= 0.4
		}
	}
	// A finished run that never reached the number cannot be the one.
	if c.End > 0 && len(ev.Numbers) > 0 && reach(c) > 0 && !numbersFit(ev.Numbers, reach(c)) {
		score -= 0.3
	}
	if ev.Files > 0 && c.Count > 0 {
		switch {
		case c.Count < ev.Files:
			score -= 0.1
		case c.Count <= ev.Files*3/2+2:
			score += 0.1
		}
	}
	return max(0, min(score, 1))
}

// identifications ranks the candidates by how well they fit the evidence, never by the order the providers answered.
func identifications(found []Candidate, ev Evidence, preferred []string) []model.Identification {
	ranked := slices.Clone(found)
	slices.SortStableFunc(ranked, func(a, b Candidate) int { return cmp.Compare(scoreOf(b, ev, preferred), scoreOf(a, ev, preferred)) })
	out := make([]model.Identification, 0, len(ranked))
	for _, candidate := range ranked {
		detail := candidate.Title
		if candidate.Year > 0 {
			detail += " (" + strconv.Itoa(candidate.Year) + ")"
		}
		if candidate.Publisher != "" {
			detail += ", " + candidate.Publisher
		}
		score := scoreOf(candidate, ev, preferred)
		evidence := model.ExternalID{Title: detail, Date: model.YearDate(candidate.Year)}.Evidence()
		if ev.Year > 0 && candidate.Year == ev.Year && candidate.goesBy(ev.Series) {
			evidence = append(evidence, model.MatchEvidence{Kind: model.EvidenceExactTitleYear, Detail: detail})
		}
		out = append(out, model.Identification{
			Strategy:   "parse",
			ExternalID: &model.ExternalID{Provider: candidate.Provider, ExternalID: candidate.ID, Confidence: score},
			Precedence: model.PrecedenceSearched,
			Confidence: max(0.1, 0.8*score),
			Evidence:   model.WithPicture(evidence, candidate.Cover),
		})
	}
	return out
}

// fitted are the hits a person picks from, each scored for the clear-lead rule.
func fitted(found []Candidate, ev Evidence, preferred []string) []model.Identification {
	out := identifications(found, ev, preferred)
	claim := match.Facts{Titles: []string{ev.Series}}
	if ev.Year > 0 {
		claim.Date = strconv.Itoa(ev.Year)
	}
	for index := range out {
		for _, candidate := range found {
			if out[index].ExternalID == nil || out[index].ExternalID.Provider != candidate.Provider || out[index].ExternalID.ExternalID != candidate.ID {
				continue
			}
			listing := match.Facts{Titles: append([]string{candidate.Title, yearSuffix.ReplaceAllString(candidate.Title, "")}, candidate.Known...)}
			switch {
			// A run that had this issue out in the named year does not contradict it.
			case issueOfRun(candidate, ev):
				listing.Date = claim.Date
			case candidate.Year > 0:
				listing.Date = strconv.Itoa(candidate.Year)
			}
			out[index].Fit = match.Fit(claim, listing)
			if len(ev.IDs) > 0 {
				out[index].Fit.Contradiction = "id"
			}
		}
	}
	return out[:min(len(out), candidatesShown)]
}

// candidatesShown bounds what a person is offered; the pick itself is made over every hit.
const candidatesShown = 8

// seriesByIDs is Excluded for a series a person removed, else the id to add it from.
func (r Resolver) seriesByIDs(ctx context.Context, ids map[string]string, hint Hint, confidence float64) (int64, *model.ExternalID) {
	if r.Service.IsExcluded(ctx, ids) {
		return works.Excluded, nil
	}
	for _, provider := range append(slices.Clone(seriesProviders), r.Service.definitionsOf(ids)...) {
		if id := ids[provider]; id != "" {
			external := model.ExternalID{Provider: provider, ExternalID: id, Confidence: confidence, Title: hint.Title}
			if hint.Year > 0 {
				external.Date = strconv.Itoa(hint.Year)
			}
			r.Named.Keep(external, NamedSeries{ids: ids, hint: hint})
			return 0, &external
		}
	}
	return 0, nil
}

// profileOf is the quality profile a library gives what it adds by itself.
func (r Resolver) profileOf(categoryID int64) int64 {
	if category, ok := r.Categories.Category(categoryID); ok {
		return r.Categories.ProfileFor(category, r.DefaultProfileID)
	}
	return r.DefaultProfileID
}

// EnsureWork implements batch.WorkAdder: it stores the series in the library the file is in, unmonitored: its files, not
// the provider's whole back catalogue, are what the person has asked to keep.
func (r Resolver) EnsureWork(ctx context.Context, categoryID int64, external model.ExternalID, asked string) (int64, bool, error) {
	asked = cmp.Or(asked, batch.AskedMonitor(ctx))
	named, kept := r.Named.Take(external)
	if !kept {
		named = NamedSeries{ids: map[string]string{external.Provider: external.ExternalID}}
	}
	category, found := r.Categories.Category(categoryID)
	if !found {
		return 0, false, fmt.Errorf("comic: library %d is unknown", categoryID)
	}
	var result AddResult
	_, _, err := media.AddFast(ctx, r.Enrich, func(ctx context.Context) (int64, bool, error) {
		var err error
		result, err = r.Service.Add(ctx, AddRequest{IDs: named.ids, Hint: named.hint, CategoryID: categoryID, ProfileID: r.Categories.ProfileFor(category, r.DefaultProfileID), Monitor: askedMonitor(asked)})
		return result.WorkID, result.Created, err
	})
	if err != nil {
		r.warn("add", named.hint.Title, err)
		return 0, false, err
	}
	r.Service.Reader.ForgetTitles(MediaType, categoryID)
	return result.WorkID, result.Created, nil
}

// askedMonitor is what an import asked a new series to be monitored for; a series is otherwise added unmonitored.
func askedMonitor(asked string) MonitorOption {
	switch asked {
	case batch.MonitorAll:
		return MonitorAll
	case batch.MonitorFuture:
		return MonitorFuture
	case string(MonitorMissing), string(MonitorFirst), string(MonitorLatest):
		return MonitorOption(asked)
	default:
		return MonitorNone
	}
}

func (r Resolver) warn(what, title string, err error) {
	if r.Logger != nil {
		r.Logger.Warn("comic resolve failed", slog.String("step", what), slog.String("title", title), slog.Any("error", err))
	}
}
