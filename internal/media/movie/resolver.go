package movie

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
)

// ExcludedMovie is what Resolve answers for a movie the user deleted and asked not to see again: not a place to put the
// file, and not something to queue for review either.
const ExcludedMovie = works.Excluded

// searchLimit is how many hits one search keeps.
const searchLimit = 10

// Resolver finds the movie a file is: an id in its name or nfo, a title and year of a movie the library holds, or a
// single exact title-and-year hit at the providers, which it adds. Anything less clear is a person's decision.
type Resolver struct {
	Service          Service
	Reader           library.SeriesReader
	Logger           *slog.Logger
	DefaultProfileID int64
	Categories       interface {
		Category(id int64) (settings.Category, bool)
		ProfileFor(category settings.Category, fallback int64) int64
	}
	Locks *keyedlock.Locks
	// Enrich asks a created work's slow providers afterwards; nil asks none.
	Enrich func(ctx context.Context, workID int64)
	// Aliases are the names an alias list gives a work of a title; nil knows none.
	Aliases func(ctx context.Context, mediaType string, categoryID int64, title string) []string
	// Lists say what a name the library does not hold stands for; nil knows nothing.
	Lists works.ListedLookup
	// Threshold is import.auto_commit_confidence; nil takes its default.
	Threshold func() float64
}

var _ batch.WorkAdder = Resolver{}

// Resolve answers the work a parsed name (and the ids its nfo names) is: the film the library holds, or the provider id of
// the one to add (ENSURE adds it, IDENTIFY changes nothing); neither when it could not be placed, in which case the
// candidates say what was considered. ExcludedMovie is a film a person removed.
func (r Resolver) Resolve(ctx context.Context, categoryID int64, info parsemovie.Info, named IDs) (int64, *model.ExternalID, []model.Identification) {
	ids := IDs{TMDB: info.TMDB, IMDb: info.IMDb}
	if ids == (IDs{}) {
		ids = named
	}
	if r.Locks != nil {
		key := strconv.FormatInt(categoryID, 10) + "|" + parsetv.CleanTitle(info.Title) + "|" + strconv.Itoa(info.Year)
		if ids != (IDs{}) {
			key = strconv.FormatInt(categoryID, 10) + "|" + strconv.FormatInt(ids.TMDB, 10) + ids.IMDb
		}
		defer r.Locks.Lock(key)()
	}
	if ids != (IDs{}) {
		if id, external := r.byID(ctx, ids, 1, info.Title, info.Year); id != 0 || external != nil {
			return id, external, nil
		}
	}
	if strings.TrimSpace(info.Title) == "" {
		return 0, nil, nil
	}
	// A promo named exactly like a held film is not that film.
	if id, found := r.inLibrary(ctx, categoryID, info); found && !r.promotes(info, append([]string{info.Title}, info.AllTitles...)) {
		return id, nil, nil
	}
	candidates, err := r.Service.Search(ctx, info.Title, info.Year, searchLimit)
	if err != nil {
		r.warn("movie lookup failed", info.Title, err)
		if len(info.AllTitles) < 2 {
			return 0, nil, nil
		}
	}
	if len(candidates) == 0 && err == nil && info.Year > 0 {
		// The provider filters by exact year; a film dated a year off by one is only found without it.
		candidates, _ = r.Service.Search(ctx, info.Title, 0, searchLimit)
	}
	for _, alternative := range info.AllTitles[min(1, len(info.AllTitles)):] {
		more, altErr := r.Service.Search(ctx, alternative, info.Year, searchLimit)
		if altErr == nil {
			candidates = append(candidates, more...)
		}
	}
	standing := works.ListsSay(ctx, r.Lists, MediaType, categoryID, works.ListedWork, append([]string{info.Title}, info.AllTitles...)...)
	for _, name := range standing.Names() {
		if more, err := r.Service.Search(ctx, name, info.Year, searchLimit); err == nil {
			for _, hit := range more {
				if !slices.ContainsFunc(candidates, hit.is) {
					candidates = append(candidates, hit)
				}
			}
		}
	}
	standing.Mark(len(candidates), func(i int) works.Candidate { return candidates[i].listedAs() }, func(i int, said string) {
		candidates[i].Known = append(candidates[i].Known, said)
	})
	if r.Aliases != nil {
		for i := range candidates {
			candidates[i].Listed = r.Aliases(ctx, MediaType, categoryID, candidates[i].Title)
		}
	}
	if pick, confidence, ok := r.pickByLength(ctx, categoryID, candidates, info); ok && model.AcceptsFolderMatch(confidence, r.Threshold) && r.isTheFilm(ctx, categoryID, pick, info) {
		if id, external := r.byID(ctx, IDs{TMDB: pick.TMDBID, IMDb: pick.IMDbID}, confidence, pick.Title, pick.Year); id != 0 || external != nil {
			return id, external, nil
		}
	}
	if pick, ok := r.byLeadingWords(ctx, info); ok && model.AcceptsFolderMatch(model.FolderLooseMatch, r.Threshold) && r.isTheFilm(ctx, categoryID, pick, info) {
		if id, external := r.byID(ctx, IDs{TMDB: pick.TMDBID, IMDb: pick.IMDbID}, model.FolderLooseMatch, pick.Title, pick.Year); id != 0 || external != nil {
			return id, external, nil
		}
	}
	return 0, nil, r.fitted(ctx, categoryID, candidates, info, named)
}

// isTheFilm holds a picked film against its name: one that goes on after the title, is only the title's end or
// promotes the film is the film only when the file's length says so.
func (r Resolver) isTheFilm(ctx context.Context, categoryID int64, pick Candidate, info parsemovie.Info) bool {
	if !goesOn(pick, info) && !endsOnly(pick, info) && !r.promotes(info, pick.names()) {
		return true
	}
	return info.DurationSec >= 60 && r.runtimeFits(ctx, categoryID, pick, info.DurationSec, false)
}

// promotes reports a name, of the file or of the folder that named the film, that promotes it: a file a download
// client renamed says so only by its folder.
func (r Resolver) promotes(info parsemovie.Info, titles []string) bool {
	return releasename.NamesPromo(info.ReleaseTitle, titles...) || releasename.NamesPromo(info.FolderRelease, titles...)
}

var remark = regexp.MustCompile(`\s*(?:\([^()]*\)|\[[^][]*\])\s*$`)

// goesOn says every title of the name that starts as the film's does carries on past it.
func goesOn(pick Candidate, info parsemovie.Info) bool {
	longer := false
	for _, named := range append([]string{info.Title}, info.AllTitles...) {
		// A remark in brackets at the end is no title word.
		named = remark.ReplaceAllString(named, "")
		words := titleWords(named)
		for _, title := range pick.names() {
			listed := titleWords(title)
			switch {
			case len(listed) == 0:
			case titleKey(named) == titleKey(title) || match.NamesOneWork(named, pick.names()):
				return false
			case len(words) > len(listed) && slices.Equal(words[:len(listed)], listed):
				longer = true
			}
		}
	}
	return longer
}

// maxLengthChecks bounds the namesakes asked for their runtime.
const maxLengthChecks = 3

// pickByLength is pickCandidate held against the file's length where other films share the title: a short and a feature
// of one name are told apart by nothing else. With none of them near the file's length a person decides.
func (r Resolver) pickByLength(ctx context.Context, categoryID int64, candidates []Candidate, info parsemovie.Info) (Candidate, float64, bool) {
	pick, confidence, ok := pickCandidate(candidates, info)
	if ok && info.DurationSec < 60 && namesakeOfTheExactYearBelowTheNearHit(candidates, info) {
		return Candidate{}, 0, false
	}
	if !ok || info.DurationSec < 60 {
		return pick, confidence, ok
	}
	var namesakes []Candidate
	for _, candidate := range candidates {
		if !candidate.is(pick) && titleKey(candidate.Title) == titleKey(pick.Title) && !slices.ContainsFunc(namesakes, candidate.is) {
			namesakes = append(namesakes, candidate)
		}
	}
	if len(namesakes) == 0 || r.runtimeFits(ctx, categoryID, pick, info.DurationSec, true) {
		return pick, confidence, true
	}
	asked := 0
	for _, candidate := range namesakes {
		if asked == maxLengthChecks || info.Year != 0 && !yearsAgree(candidate.Year, info.Year) {
			continue
		}
		asked++
		if r.runtimeFits(ctx, categoryID, candidate, info.DurationSec, false) {
			return candidate, model.FolderLooseMatch, true
		}
	}
	return Candidate{}, 0, false
}

// namesakeOfTheExactYearBelowTheNearHit is true when the provider's best hit has the name and a year off by one while a
// lesser one of the name is dated exactly the folder's year: with no file length to tell them apart either may be the film, so a person looks (Review lists both).
func namesakeOfTheExactYearBelowTheNearHit(candidates []Candidate, info parsemovie.Info) bool {
	wanted := map[string]bool{}
	for _, title := range append([]string{info.Title}, info.AllTitles...) {
		wanted[parsetv.CleanTitle(title)], wanted[titleKey(title)] = true, true
	}
	named := func(candidate Candidate) bool {
		return wanted[parsetv.CleanTitle(candidate.Title)] || wanted[titleKey(candidate.Title)]
	}
	if info.Year == 0 || len(candidates) < 2 || !named(candidates[0]) || candidates[0].Year == info.Year || !yearsAgree(candidates[0].Year, info.Year) {
		return false
	}
	return slices.ContainsFunc(candidates[1:], func(lesser Candidate) bool { return named(lesser) && lesser.Year == info.Year })
}

// runtimeFits says a film's listed runtime is near a file's length, wide enough for a long cut; unknown answers when
// no runtime can be read.
func (r Resolver) runtimeFits(ctx context.Context, categoryID int64, candidate Candidate, fileSec int, unknown bool) bool {
	listed, err := r.Service.FetchFor(ctx, categoryID, IDs{TMDB: candidate.TMDBID, IMDb: candidate.IMDbID})
	if err != nil || listed.RuntimeMin <= 0 {
		return unknown
	}
	ratio := float64(fileSec) / float64(listed.RuntimeMin*60)
	return ratio >= 0.6 && ratio <= 1.6
}

// maxPrefixSearches is how many words are dropped, from each end in turn, in the extra searches one unplaced name costs.
const maxPrefixSearches = 2

// byLeadingWords finds a film whose provider title is only the start of a longer folder name ("Phineas and Ferb Night of
// the Living Pharmacists" for "Phineas and Ferb: Night of the Living Pharmacists"): the name is searched by fewer leading
// or trailing words, and only a hit of the folder's exact year whose title the folder name begins or ends with is taken.
func (r Resolver) byLeadingWords(ctx context.Context, info parsemovie.Info) (Candidate, bool) {
	words := strings.Fields(info.Title)
	if info.Year == 0 || len(words) < 4 {
		return Candidate{}, false
	}
	var queries []string
	for drop := 1; drop <= maxPrefixSearches && len(words)-drop >= 2; drop++ {
		queries = append(queries, strings.Join(words[:len(words)-drop], " "), strings.Join(words[drop:], " "))
	}
	for _, query := range queries {
		found, err := r.Service.Search(ctx, query, info.Year, searchLimit)
		if err != nil {
			return Candidate{}, false
		}
		for _, candidate := range found {
			if candidate.Year == info.Year && wordsBound(info.Title, candidate.Title) {
				return candidate, true
			}
		}
	}
	return Candidate{}, false
}

func (r Resolver) warn(message, title string, err error) {
	if r.Logger != nil {
		r.Logger.Warn(message, slog.String("title", title), slog.Any("error", err))
	}
}

// byID places a name that carries a TMDB or IMDb id: the movie held under it, else the id to add it from (0 and nil for a
// name no id of a movie can be made of).
func (r Resolver) byID(ctx context.Context, ids IDs, confidence float64, title string, year int) (int64, *model.ExternalID) {
	if ids.TMDB > 0 {
		if id, held, err := r.Service.Series.WorkByProviderID(ctx, MediaType, ProviderTMDB, strconv.FormatInt(ids.TMDB, 10)); err == nil && held {
			return id, nil
		}
	}
	if ids.IMDb != "" {
		if id, held, err := r.Service.Series.WorkByProviderID(ctx, MediaType, ProviderIMDb, ids.IMDb); err == nil && held {
			return id, nil
		}
	}
	if r.Service.IsExcluded(ctx, ids) {
		return ExcludedMovie, nil
	}
	date := ""
	if year > 0 {
		date = strconv.Itoa(year)
	}
	switch {
	case ids.TMDB > 0:
		return 0, &model.ExternalID{Provider: ProviderTMDB, ExternalID: strconv.FormatInt(ids.TMDB, 10), Confidence: confidence, Title: title, Date: date}
	case ids.IMDb != "":
		return 0, &model.ExternalID{Provider: ProviderIMDb, ExternalID: ids.IMDb, Confidence: confidence, Title: title, Date: date}
	}
	return 0, nil
}

// inLibrary finds a movie the category holds under this title (or an alias of it) in this year, give or take one: a
// film dated at its festival and at its release is the same film.
func (r Resolver) inLibrary(ctx context.Context, categoryID int64, info parsemovie.Info) (int64, bool) {
	wanted := map[string]bool{}
	for _, title := range append([]string{info.Title}, info.AllTitles...) {
		wanted[parsetv.CleanTitle(title)] = true
	}
	titles, err := r.Reader.TitlesMatching(ctx, MediaType, categoryID, parsetv.CleanTitle, slices.Collect(maps.Keys(wanted)))
	if err != nil {
		return 0, false
	}
	canonical := map[int64]string{}
	for _, held := range titles {
		if held.Canonical {
			canonical[held.WorkID] = titleKey(held.Title)
		}
	}
	var found []int64
	for _, held := range titles {
		if !wanted[parsetv.CleanTitle(held.Title)] || !yearsAgree(int(held.Year), info.Year) {
			continue
		}
		// An alias that is only part of the film's own title ("Saxewtvei" for Guillermo del Toro's) names another film as well.
		if !held.Canonical && strings.Contains(canonical[held.WorkID], titleKey(held.Title)) {
			continue
		}
		if len(found) == 0 || found[len(found)-1] != held.WorkID {
			found = append(found, held.WorkID)
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	if len(found) > 1 {
		return 0, false
	}
	return works.FuzzyHeld(ctx, r.Reader, MediaType, categoryID, append([]string{info.Title}, info.AllTitles...), func(held library.SeriesTitle) bool {
		return yearsAgree(int(held.Year), info.Year)
	})
}

// yearsAgree says two years are the same film's: equal, one apart, or one of them unknown while the other is given.
func yearsAgree(held, named int) bool {
	if held == 0 || named == 0 {
		return named != 0 || held == 0
	}
	diff := held - named
	return diff >= -1 && diff <= 1
}

// Named is the film a person named: the one held under the id, else the one added from it; 0 when it is excluded or cannot be added.
func (r Resolver) Named(ctx context.Context, categoryID int64, ids IDs) int64 {
	id, external := r.byID(ctx, ids, 1, "", 0)
	if external == nil {
		return id
	}
	added, _, err := r.EnsureWork(ctx, categoryID, *external, "")
	if err != nil {
		return 0
	}
	return added
}

// EnsureWork implements batch.WorkAdder, ENSURE for a film the library does not hold: it fetches and stores it with the category's profile and monitoring.
func (r Resolver) EnsureWork(ctx context.Context, categoryID int64, external model.ExternalID, asked string) (int64, bool, error) {
	asked = cmp.Or(asked, batch.AskedMonitor(ctx))
	ids, err := namedIDs(external.Provider, external.ExternalID)
	if err != nil {
		return 0, false, err
	}
	profile := r.DefaultProfileID
	monitor := MonitorMovieOnly
	if category, ok := r.Categories.Category(categoryID); ok {
		profile = r.Categories.ProfileFor(category, profile)
		if category.TVMonitor == settings.TVMonitorNone {
			monitor = MonitorNone
		}
	}
	switch asked {
	case batch.MonitorNone, batch.MonitorFuture:
		monitor = MonitorNone
	case batch.MonitorAll, string(MonitorMovieOnly):
		monitor = MonitorMovieOnly
	case string(MonitorMovieAndCollection):
		monitor = MonitorMovieAndCollection
	}
	var result AddResult
	_, _, err = media.AddFast(ctx, r.Enrich, func(ctx context.Context) (int64, bool, error) {
		var err error
		result, err = r.Service.Add(ctx, AddRequest{IDs: ids, CategoryID: categoryID, ProfileID: profile, Monitor: monitor})
		return result.WorkID, result.Created, err
	})
	if err != nil {
		r.warn("movie could not be added", external.ExternalID, err)
		return 0, false, err
	}
	r.Reader.ForgetTitles(MediaType, categoryID)
	return result.WorkID, result.Created, nil
}

// rankedWell is how far down a provider's own ranking a hit whose year is off by one may sit and still be taken; of two
// films sharing a title and year the provider's better known is first, as Radarr takes it.
const rankedWell = 3

// pickCandidate chooses the first hit with the named title and a year that agrees, when it is among the provider's top
// few. With no year named it chooses the one hit of that title, if no other hit shares it, or the provider's only hit when its title ends the name; with no such hit, the
// provider's first, when its year is exactly the named one and one title is the other's beginning or end.
func pickCandidate(candidates []Candidate, info parsemovie.Info) (Candidate, float64, bool) {
	wanted := map[string]bool{}
	for _, title := range append([]string{info.Title}, info.AllTitles...) {
		wanted[parsetv.CleanTitle(title)], wanted[titleKey(title)] = true, true
	}
	named := func(candidate Candidate) bool {
		return wanted[parsetv.CleanTitle(candidate.Title)] || wanted[titleKey(candidate.Title)] || namesOriginalTitle(candidate, info) ||
			len(candidate.Known) > 0 || match.NamesOneWork(info.Title, candidate.names())
	}
	if info.Year == 0 {
		var sole Candidate
		same := 0
		for rank, candidate := range candidates {
			if rank < rankedWell && named(candidate) {
				sole, same = candidate, same+1
			}
		}
		if same == 0 && len(candidates) == 1 && (wordsBound(info.Title, candidates[0].Title) || wordsBound(candidates[0].Title, info.Title)) {
			// The one film the provider lists for the whole name, whose title the name only prefixes ("Studio Name Film Title").
			return candidates[0], model.FolderLooseMatch, true
		}
		if same != 1 {
			return Candidate{}, 0, false
		}
		return sole, model.FolderLooseMatch, true
	}
	// An exact year beats a year off by one, wherever each sits in the first few.
	for _, exactYear := range []bool{true, false} {
		for rank, candidate := range candidates {
			// An exact title in the exact year needs no good rank: "Hell" (2011) sits below "Drag Me to Hell".
			if rank >= rankedWell && !exactYear {
				break
			}
			sameYear := candidate.Year == info.Year
			if named(candidate) && yearsAgree(candidate.Year, info.Year) && sameYear == exactYear {
				if exactYear {
					return candidate, model.FolderExactMatch, true
				}
				return candidate, model.FolderLooseMatch, true
			}
		}
	}
	// The one hit of the year whose title differs only in saying "The Movie".
	var formless []Candidate
	for _, candidate := range candidates {
		if candidate.Year == info.Year && titlekey.SameButForForm(candidate.Title, info.Title) {
			formless = append(formless, candidate)
		}
	}
	if len(formless) == 1 {
		return formless[0], model.FolderLooseMatch, true
	}
	if len(candidates) > 0 && candidates[0].Year == info.Year && (wordsBound(info.Title, candidates[0].Title) || wordsBound(candidates[0].Title, info.Title)) {
		return candidates[0], model.FolderLooseMatch, true
	}
	return Candidate{}, 0, false
}

// namesOriginalTitle says the film's title in its own language is the name the file carries: a release names a foreign
// film as its country does, where the provider's own title is English ("Elexa Et Amis" for "Elexa & Friends").
func namesOriginalTitle(candidate Candidate, info parsemovie.Info) bool {
	if candidate.OriginalTitle == "" {
		return false
	}
	original := titleWords(candidate.OriginalTitle)
	for _, title := range append([]string{info.Title}, info.AllTitles...) {
		if words := titleWords(title); len(words) > 0 && slices.Equal(words, original) {
			return true
		}
	}
	return false
}

// connectorWords are the words that join two names in the languages releases come in, read as one.
var connectorWords = map[string]bool{"and": true, "et": true, "und": true, "y": true, "e": true, "en": true, "och": true}

// titleWords is a title's accent-folded words with every connector as "and".
func titleWords(title string) []string {
	words := strings.Fields(titlekey.Fold(title, titlekey.Words))
	for i, word := range words {
		if connectorWords[word] {
			words[i] = "and"
		}
	}
	return words
}

// titleKey is a title's letters and digits alone, apostrophes gone ("Straight A's" is "Straight As"): CleanTitle also drops
// articles, which turns "L.A." into "l".
func titleKey(title string) string { return titlekey.Fold(title, titlekey.Compact) }

// wordsBound says the shorter title is the longer one's first or last words and has at least two ("Borat Subsequent
// Moviefilm" and its provider title with the full Kazakh subtitle, "Almeeg of Vix 3 Dguzoli Haheix" and "Dguzoli Haheix").
func wordsBound(long, short string) bool {
	isWord := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	longWords, shortWords := strings.FieldsFunc(strings.ToLower(long), isWord), strings.FieldsFunc(strings.ToLower(short), isWord)
	if len(shortWords) < 2 || len(shortWords) >= len(longWords) {
		return false
	}
	return slices.Equal(longWords[:len(shortWords)], shortWords) || slices.Equal(longWords[len(longWords)-len(shortWords):], shortWords)
}

// endsOnly says the name is no more than the end of the film's title: part of a title names another thing as often.
func endsOnly(pick Candidate, info parsemovie.Info) bool {
	end := false
	for _, named := range append([]string{info.Title}, info.AllTitles...) {
		words := titleWords(named)
		for _, title := range pick.names() {
			listed := titleWords(title)
			switch {
			case len(words) == 0 || len(listed) == 0:
			case titleKey(named) == titleKey(title) || match.NamesOneWork(named, pick.names()):
				return false
			case len(words) < len(listed) && slices.Equal(listed[len(listed)-len(words):], words) && !slices.Equal(listed[:len(words)], words):
				end = true
			}
		}
	}
	return end
}

// fitted are the hits a person picks from, each scored for the clear-lead rule. A file's ids that named nothing speak
// against every hit, and a length the best one cannot have against it.
func (r Resolver) fitted(ctx context.Context, categoryID int64, candidates []Candidate, info parsemovie.Info, named IDs) []model.Identification {
	out := identifications(candidates)
	claim := match.Facts{Titles: append([]string{info.Title}, info.AllTitles...)}
	if info.Year > 0 {
		claim.Date = strconv.Itoa(info.Year)
	}
	listing := func(index int) match.Facts {
		candidate := candidates[index]
		facts := match.Facts{Titles: append([]string{candidate.Title, candidate.OriginalTitle}, candidate.Known...), Also: candidate.Listed}
		if candidate.Year > 0 {
			facts.Date = strconv.Itoa(candidate.Year)
		}
		return facts
	}
	for index := range candidates {
		out[index].Fit = match.Fit(claim, listing(index))
		if named != (IDs{}) {
			out[index].Fit.Contradiction = "id"
		}
	}
	match.Refit(claim, out, listing, func(index int) []string { return r.Service.otherTitles(ctx, candidates[index].TMDBID) }, nil)
	best := 0
	for index := range out {
		if out[index].Fit.Score > out[best].Fit.Score {
			best = index
		}
	}
	if len(out) > 0 && info.DurationSec >= 60 && out[best].Fit.Score >= model.ClearLeadFloor && !r.runtimeFits(ctx, categoryID, candidates[best], info.DurationSec, true) {
		out[best].Fit.Contradiction = "length"
	}
	r.weighRuntimes(ctx, categoryID, candidates, out, info)
	return out
}

func identifications(candidates []Candidate) []model.Identification {
	out := make([]model.Identification, 0, len(candidates))
	for rank, candidate := range candidates {
		provider, externalID := candidate.ref()
		out = append(out, model.Identification{
			Strategy:    "parse",
			ProviderTop: rank == 0,
			ExternalID:  &model.ExternalID{Provider: provider, ExternalID: externalID, Confidence: 1 - 0.05*float64(rank)},
			Precedence:  model.PrecedenceSearched,
			Confidence:  max(0.1, 0.6-0.05*float64(rank)),
			Evidence:    model.ExternalID{Title: candidate.Title, Date: model.YearDate(candidate.Year), Picture: candidate.Poster}.Evidence(),
		})
	}
	return out
}
