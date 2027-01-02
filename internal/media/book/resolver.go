package book

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/edition"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
)

// Excluded is what Resolve answers for a book a person removed and asked not to see again: not a place to put the
// file, and not something to queue for review either.
const Excluded = works.Excluded

// searchLimit is how many hits one search keeps.
const searchLimit = 10

// rankedWell is how far down a provider's own ranking an exact title may sit and still be taken when no author is named.
const rankedWell = 3

// Categories is the library settings a resolver reads.
type Categories interface {
	Category(id int64) (settings.Category, bool)
	ProfileFor(category settings.Category, fallback int64) int64
}

// Resolver finds the book a file or folder is: an id in its name, a title of a book the library holds, or a single
// exact title-and-author hit at the providers, which it adds. Anything less clear is a person's decision.
type Resolver struct {
	Service          Service
	Logger           *slog.Logger
	DefaultProfileID int64
	Categories       Categories
	Locks            *keyedlock.Locks
	// Enrich asks a created work's slow providers afterwards; nil asks none.
	Enrich func(ctx context.Context, workID int64)
	// Threshold is import.auto_commit_confidence; nil takes its default.
	Threshold func() float64
	// Languages are the editions the library prefers, best first (ISO 639-1); nil prefers none.
	Languages func(categoryID int64) []string
	// Lists say what a name the library does not hold stands for; nil knows nothing.
	Lists works.ListedLookup
	// TitleOfIDs answers the title the providers give an id; nil asks the service. It exists so a test needs no provider.
	TitleOfIDs func(ctx context.Context, categoryID int64, ids IDs) (title string, ok bool)
	// Named keeps what IDENTIFY read of a book it names for ENSURE; nil keeps nothing.
	Named *works.PendingAdds[NamedBook]
	// LookOnly keeps PlaceEpisodes from adding a show: an import's match changes nothing.
	LookOnly bool
}

var _ batch.WorkAdder = Resolver{}

// NamedBook is what the resolver read of a book it will add: every id known and the hint that finds it.
type NamedBook struct {
	ids  IDs
	hint Hint
	// fallback is stored when no source answers: what a person saw of the book when picking it.
	fallback *Book
}

// NewNamedBooks is the store a Resolver keeps what it read of the books it will add in.
func NewNamedBooks() *works.PendingAdds[NamedBook] { return works.NewPendingAdds[NamedBook]() }

// Resolve answers the work a parsed name is: 0 when it could not be placed, in which case the candidates say what was
// considered, or Excluded; answered is false when a provider failed, so nothing is known of the name.
func (r Resolver) Resolve(ctx context.Context, categoryID int64, info parsebook.Info) (workID int64, external *model.ExternalID, candidates []model.Identification, answered bool) {
	ids := IDs{ISBN: info.ISBN, ASIN: info.ASIN}
	if !r.Service.Format.ByFolder {
		ids.ASIN = ""
	}
	if info.EmbeddedISBN && !ids.Empty() && !r.embeddedISBNAgrees(ctx, categoryID, ids, info) {
		info.ISBN, ids.ISBN, info.EmbeddedISBN = "", "", false
	}
	if r.Locks != nil {
		key := strconv.FormatInt(categoryID, 10) + "|" + parsebook.CleanTitle(info.Title) + "|" + parsebook.AuthorKey(info.Author)
		if !ids.Empty() {
			key = strconv.FormatInt(categoryID, 10) + "|" + ids.ISBN + ids.ASIN
		}
		defer r.Locks.Lock(key)()
	}
	if !ids.Empty() {
		if id, named := r.bookByIDs(ctx, ids, Hint{}, 1); id != 0 || named != nil {
			if named != nil {
				described := named.Described(info.Title, "", info.Author)
				named = &described
			}
			return id, named, nil, true
		}
	}
	if strings.TrimSpace(info.Title) == "" {
		return 0, nil, nil, true
	}
	held, byAuthor := r.inLibrary(ctx, categoryID, info)
	if held != 0 && byAuthor {
		return held, nil, nil, true
	}
	found := r.find(ctx, categoryID, info)
	if found.failed {
		return 0, nil, nil, false
	}
	if confidence := r.confidenceOf(found, info, ids); found.ok && model.AcceptsFolderMatch(confidence, r.Threshold) {
		if id, named := r.bookByIDs(ctx, found.picked.IDs, Hint{Title: found.picked.Title, Author: found.picked.Author}, confidence); id != 0 || named != nil {
			return id, named, nil, true
		}
	}
	if held != 0 {
		return held, nil, nil, true
	}
	return 0, nil, r.fitted(found, info, ids), true
}

// embeddedISBNAgrees is false when the book a file's own ISBN names has nothing in common with what its name reads as:
// such files exist mis-tagged with another book's ISBN. Unknown (no name reading, no answer) trusts the id.
func (r Resolver) embeddedISBNAgrees(ctx context.Context, categoryID int64, ids IDs, info parsebook.Info) bool {
	readings := nameReadings(info)
	if len(readings) == 0 {
		return true
	}
	var title string
	var ok bool
	if r.TitleOfIDs != nil {
		title, ok = r.TitleOfIDs(ctx, categoryID, ids)
	} else if book, err := r.Service.FetchFor(ctx, categoryID, ids, Hint{}); err == nil {
		title, ok = book.Title, true
	}
	if !ok || strings.TrimSpace(title) == "" {
		return true
	}
	return slices.ContainsFunc(readings, func(reading string) bool { return titlesShareWords(reading, title) })
}

// nameReadings are the titles the file's name reads as, whatever its own metadata then put first.
func nameReadings(info parsebook.Info) []string {
	if info.TitleUnbacked {
		return info.NameTitles
	}
	return slices.DeleteFunc(append([]string{info.Title}, info.Titles...), func(reading string) bool { return strings.TrimSpace(reading) == "" })
}

// titlesShareWords is true when one title holds at least two thirds of the other's words (the shorter counted).
func titlesShareWords(a, b string) bool {
	wordsA, wordsB := significantWords(a), significantWords(b)
	if len(wordsA) == 0 || len(wordsB) == 0 {
		return false
	}
	shared := 0
	for word := range wordsA {
		if wordsB[word] {
			shared++
		}
	}
	return shared*3 >= min(len(wordsA), len(wordsB))*2
}

func significantWords(title string) map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.Fields(parsebook.CleanTitle(title)) {
		if len([]rune(word)) >= 3 {
			words[word] = true
		}
	}
	return words
}

// capBelowThreshold keeps a title that only the file's own metadata gave out of an automatic placement: such files exist mis-tagged.
const capBelowThreshold = 0.01

// confidenceOf is the pick's confidence, held below the threshold when no id of the file's own says the book and its
// title came from the file's metadata alone, unbacked by the name, or the files play for another length.
func (r Resolver) confidenceOf(f found, info parsebook.Info, ids IDs) float64 {
	if f.unbacked && !f.picked.namesID(ids) && !f.picked.namedBy(info) || f.picked.runsOtherwise(info) && !f.picked.namesID(ids) {
		return min(f.confidence, r.floor()-capBelowThreshold)
	}
	return f.confidence
}

func (r Resolver) floor() float64 {
	if r.Threshold != nil {
		return r.Threshold()
	}
	return model.FolderLooseMatch
}

// namesID is true when the candidate carries one of the ids the file itself gave.
func (c Candidate) namesID(ids IDs) bool {
	return (ids.ISBN != "" && c.IDs.ISBN == ids.ISBN) || (ids.ASIN != "" && c.IDs.ASIN == ids.ASIN)
}

// namedBy is true when the name itself reads as this book: its title, by the author the book is by. A tag that adds
// the series to the title ("Title - Series 5") then costs nothing.
func (c Candidate) namedBy(info parsebook.Info) bool {
	if info.Author == "" || !c.namesAuthor(info.Author) {
		return false
	}
	title, bare := parsebook.CleanTitle(c.Title), parsebook.CleanTitle(trailingEdition.ReplaceAllString(c.Title, ""))
	return slices.ContainsFunc(info.NameTitles, func(reading string) bool {
		read := parsebook.CleanTitle(reading)
		return read != "" && read != parsebook.CleanTitle(info.Author) && (read == title || read == bare)
	})
}

// found is what the search for a parsed name came to.
type found struct {
	candidates []Candidate
	picked     Candidate
	confidence float64
	ok, failed bool
	// unbacked: the title is the file's own metadata and no reading of its name says the same.
	unbacked bool
	// reading names a reading other than the name's own that found the book; empty for the usual one.
	reading string
}

// readingExchanged says the name was read with its author and title the other way round.
const readingExchanged = "author and title exchanged"

// find searches the providers for the book a name is: its title and author first, then the two exchanged (a name
// the other way round finds nothing), then each other reading of the title.
func (r Resolver) find(ctx context.Context, categoryID int64, info parsebook.Info) found {
	out := found{unbacked: info.TitleUnbacked}
	placed := func(hits []Candidate) bool { _, _, ok := pickCandidate(hits, info); return ok }
	candidates, err := r.Service.SearchUntil(ctx, categoryID, info.Title, info.Author, searchLimit, placed)
	if err != nil {
		r.warn("book lookup failed", info.Title, err)
		out.failed = true
		return out
	}
	if len(candidates) == 0 && info.Author != "" {
		// A folder above a book is often its series, not its author.
		if candidates, err = r.Service.Search(ctx, categoryID, info.Title, "", searchLimit); err != nil {
			r.warn("book lookup failed", info.Title, err)
			out.failed = true
			return out
		}
	}
	candidates = r.listed(ctx, categoryID, info, candidates)
	candidates = r.editionsOf(candidates, categoryID, info)
	out.candidates = candidates
	out.picked, out.confidence, out.ok = pickCandidate(candidates, info)
	if !out.ok && info.Author != "" && info.Title != "" {
		swapped := parsebook.Info{Author: info.Title, Title: info.Author}
		if hits, err := r.Service.Search(ctx, categoryID, swapped.Title, swapped.Author, searchLimit); err == nil {
			if pick, confidence, ok := pickCandidate(hits, swapped); ok {
				out.picked, out.confidence, out.ok, out.reading = pick, confidence, true, readingExchanged
			}
			if len(out.candidates) == 0 {
				out.candidates = hits
				out.reading = readingExchanged
			}
		}
	}
	for _, reading := range otherReadings(info) {
		if out.ok {
			break
		}
		// The name's best reading may be only its subtitle ("A Novel"): each other reading is searched on its own.
		hits, err := r.Service.Search(ctx, categoryID, reading, info.Author, searchLimit)
		if err == nil {
			out.picked, out.confidence, out.ok = pickCandidate(r.editionsOf(hits, categoryID, info), info)
		}
	}
	return out
}

// listed adds what the alias lists say the title and the author stand for: those searches' hits, and the names for the
// books and authors they mean.
func (r Resolver) listed(ctx context.Context, categoryID int64, info parsebook.Info, found []Candidate) []Candidate {
	mediaType := r.Service.Format.MediaType
	titles := works.ListsSay(ctx, r.Lists, mediaType, categoryID, works.ListedWork, nameReadings(info)...)
	authors := works.ListsSay(ctx, r.Lists, mediaType, categoryID, works.ListedPerson, info.Author)
	found = slices.Clone(found)
	search := func(title, author string) {
		hits, err := r.Service.Search(ctx, categoryID, title, author, searchLimit)
		if err != nil {
			r.warn("book lookup failed", title, err)
		}
		for _, hit := range hits {
			if !slices.ContainsFunc(found, func(have Candidate) bool { return have.IDs == hit.IDs }) {
				found = append(found, hit)
			}
		}
	}
	for _, title := range titles.Names() {
		search(title, info.Author)
	}
	for _, author := range authors.Names() {
		search(info.Title, author)
	}
	var preferred []string
	if r.Languages != nil {
		preferred = r.Languages(categoryID)
	}
	beaten := titles.Mark(len(found), func(i int) works.Candidate {
		return works.Candidate{IDs: r.listedIDs(found[i].IDs), Titles: []string{found[i].Title, trailingEdition.ReplaceAllString(found[i].Title, "")},
			Foreign: len(preferred) > 0 && edition.Foreign(found[i].Traits.OriginalLanguage, info.Language, preferred)}
	}, func(i int, said string) {
		found[i].Known = append(slices.Clone(found[i].Known), said)
	})
	// The folder's name for an author counts as one of the book's, so the author comparisons take it.
	authors.Mark(len(found), func(i int) works.Candidate {
		return works.Candidate{Titles: append([]string{found[i].Author}, found[i].CoAuthors...)}
	}, func(i int, said string) {
		found[i].CoAuthors = append(slices.Clone(found[i].CoAuthors), said)
	})
	kept := found[:0]
	for i, candidate := range found {
		if !slices.Contains(beaten, i) {
			kept = append(kept, candidate)
		}
	}
	return kept
}

// listedIDs are a book's ids by the names a list gives its sources.
func (r Resolver) listedIDs(ids IDs) map[string]string {
	return map[string]string{
		ProviderOpenLibrary: ids.OpenLibrary, ProviderAudible: ids.ASIN, ProviderGoogleBooks: ids.GoogleBooks, ProviderISBN: ids.ISBN,
		ProviderHardcover: ids.Hardcover, ProviderITunes: ids.ITunes,
	}
}

// goesBy are the titles of a book: its source's and the listed ones.
func (c Candidate) goesBy() []string { return append([]string{c.Title}, c.Known...) }

// editionsOf keeps, of the candidates that are one book (the same title and author) in several languages, the edition the
// file's own language says, then the library's preferred one; the same rule the comic resolver applies.
func (r Resolver) editionsOf(candidates []Candidate, categoryID int64, info parsebook.Info) []Candidate {
	var preferred []string
	if r.Languages != nil {
		preferred = r.Languages(categoryID)
	}
	groups := map[string][]Candidate{}
	var order []string
	for _, candidate := range candidates {
		key := parsebook.CleanTitle(candidate.Title) + "|" + parsebook.AuthorKey(candidate.Author)
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], candidate)
	}
	var kept []Candidate
	for _, key := range order {
		editions := edition.Narrow(groups[key], func(c Candidate) string { return c.Traits.OriginalLanguage }, info.Language, preferred)
		kept = append(kept, edition.ExactSpelling(editions, func(c Candidate) string { return c.Title }, info.Title)...)
	}
	return kept
}

// maxOtherReadings bounds the extra searches one unplaced name costs.
const maxOtherReadings = 2

// otherReadings are the name's titles other than the one already searched, in the order read.
func otherReadings(info parsebook.Info) []string {
	var others []string
	for _, title := range info.Titles {
		if title != info.Title && !slices.Contains(others, title) {
			others = append(others, title)
		}
	}
	return others[:min(len(others), maxOtherReadings)]
}

func (r Resolver) warn(message, title string, err error) {
	if r.Logger != nil {
		r.Logger.Warn(message, slog.String("media_type", r.Service.Format.MediaType), slog.String("title", title), slog.Any("error", err))
	}
}

// ByIDs places a book a person named by its ids: the one held under any of them, else the one added from them. seen is
// what the person was shown of it ("Title by Author"), empty when nothing was: it finds and, with no source answering, names the book.
func (r Resolver) ByIDs(ctx context.Context, categoryID int64, ids IDs, seen model.Seen) (int64, error) {
	hint := seenAs(seen.Title)
	id, external := r.bookByIDs(ctx, ids, hint, 1)
	if external == nil {
		return id, nil
	}
	if hint.Title != "" && hint.Author != "" {
		r.Named.Keep(*external, NamedBook{ids: ids, hint: hint, fallback: &Book{
			IDs: ids, Title: hint.Title, Year: yearOf(seen.Date), Credits: []Credit{{Name: hint.Author, Role: RoleAuthor}},
		}})
	}
	added, _, err := r.EnsureWork(ctx, categoryID, *external, "")
	if errors.Is(err, ErrNoSource) {
		return 0, fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	return added, err
}

// seenAs reads a candidate's shown name, as shownAs writes it, back into title and author.
func seenAs(shown string) Hint {
	shown = strings.TrimSuffix(shown, " ("+readingExchanged+")")
	if at := strings.LastIndex(shown, " by "); at > 0 {
		return Hint{Title: shown[:at], Author: shown[at+len(" by "):]}
	}
	return Hint{Title: shown}
}

// shownAs is how a candidate is named to a person.
func shownAs(title, author, reading string) string {
	if author != "" {
		title += " by " + author
	}
	if reading != "" {
		title += " (" + reading + ")"
	}
	return title
}

// bookByIDs is the book held under any of the ids, Excluded for one a person removed, else the id to add it from.
func (r Resolver) bookByIDs(ctx context.Context, ids IDs, hint Hint, confidence float64) (int64, *model.ExternalID) {
	if id, held := r.Service.WorkByIDs(ctx, ids); held {
		return id, nil
	}
	if r.Service.IsExcluded(ctx, ids) {
		return Excluded, nil
	}
	external, ok := r.Service.Format.primaryID(ids)
	if !ok {
		return 0, nil
	}
	external.Confidence = confidence
	external.Title, external.Creator = hint.Title, hint.Author
	r.Named.Keep(external, NamedBook{ids: ids, hint: hint})
	return 0, &external
}

// primaryID is the id a book is named by when it has several.
func (f Format) primaryID(ids IDs) (model.ExternalID, bool) {
	for _, id := range []struct{ provider, value string }{
		{ProviderOpenLibrary, ids.OpenLibrary}, {ProviderHardcover, ids.Hardcover}, {ProviderGoogleBooks, ids.GoogleBooks},
		{ProviderGoodreads, ids.Goodreads}, {ProviderAudible, ids.ASIN}, {ProviderITunes, ids.ITunes}, {ProviderFantLab, ids.FantLab},
		{ProviderBookBrainz, ids.BookBrainz}, {ProviderDNB, ids.DNB}, {ProviderMusicBrainz, ids.MusicBrainz}, {ProviderISBN, ids.ISBN},
	} {
		if id.value != "" {
			return model.ExternalID{Provider: id.provider, ExternalID: id.value}, true
		}
	}
	return model.ExternalID{}, false
}

// inLibrary finds the one book the library holds under this title or an alias of it, in a year that agrees when both
// are known, 0 for none. byAuthor is false when the name gives an author the held book is not credited to: another
// author's book of the same title, or a folder named after something else, which only the providers can tell.
func (r Resolver) inLibrary(ctx context.Context, categoryID int64, info parsebook.Info) (workID int64, byAuthor bool) {
	wanted := map[string]bool{}
	for _, title := range append([]string{info.Title}, info.Titles...) {
		wanted[parsebook.CleanTitle(title)] = true
	}
	titles, err := r.Service.Reader.TitlesMatching(ctx, r.Service.Format.MediaType, categoryID, parsebook.CleanTitle, slices.Collect(maps.Keys(wanted)))
	if err != nil {
		return 0, false
	}
	var found []int64
	for _, held := range titles {
		if !wanted[parsebook.CleanTitle(held.Title)] {
			continue
		}
		if !yearsAgree(info.Year, int(held.Year), r.Service.Format.ByFolder) {
			continue
		}
		if len(found) == 0 || found[len(found)-1] != held.WorkID {
			found = append(found, held.WorkID)
		}
	}
	if len(found) == 0 {
		claimed := append([]string{info.Title}, info.Titles...)
		if id, ok := works.FuzzyHeld(ctx, r.Service.Reader, r.Service.Format.MediaType, categoryID, claimed, func(held library.SeriesTitle) bool {
			return yearsAgree(info.Year, int(held.Year), r.Service.Format.ByFolder)
		}); ok {
			found = []int64{id}
		}
	}
	if len(found) != 1 {
		return 0, false
	}
	if info.Author == "" {
		return found[0], true
	}
	authors, err := r.Service.Reader.CreditedNames(ctx, found[0], RoleAuthor)
	return found[0], err != nil || len(authors) == 0 || sameAuthor(authors, info.Author)
}

// yearsAgree compares an ebook's year within one year (a reprint at the turn of a year); an audiobook's year is its
// reading's, the work's is its first printing, so years say nothing for it.
func yearsAgree(wanted, held int, audiobook bool) bool {
	if audiobook || wanted == 0 || held == 0 {
		return true
	}
	return wanted-held <= 1 && held-wanted <= 1
}

// profileOf is the quality profile a library gives what it adds by itself.
func (r Resolver) profileOf(categoryID int64) int64 {
	if category, ok := r.Categories.Category(categoryID); ok {
		return r.Categories.ProfileFor(category, r.DefaultProfileID)
	}
	return r.DefaultProfileID
}

// EnsureWork implements batch.WorkAdder: it stores the book with the library's profile and monitoring.
func (r Resolver) EnsureWork(ctx context.Context, categoryID int64, external model.ExternalID, asked string) (int64, bool, error) {
	asked = cmp.Or(asked, batch.AskedMonitor(ctx))
	named, kept := r.Named.Take(external)
	if !kept {
		ids, ok := r.Service.Format.NamedIDs(external.Provider, external.ExternalID)
		if !ok {
			return 0, false, fmt.Errorf("%w: %s %q is not a book id", media.ErrInvalidAdd, external.Provider, external.ExternalID)
		}
		named = NamedBook{ids: ids}
	}
	profile := r.DefaultProfileID
	monitor := MonitorBook
	if category, ok := r.Categories.Category(categoryID); ok {
		profile = r.Categories.ProfileFor(category, profile)
		if category.TVMonitor == settings.TVMonitorNone {
			monitor = MonitorNone
		}
	}
	switch asked {
	case batch.MonitorNone, batch.MonitorFuture:
		monitor = MonitorNone
	case batch.MonitorAll, string(MonitorBook):
		monitor = MonitorBook
	case string(MonitorBookAndSeries):
		monitor = MonitorBookAndSeries
	}
	var result AddResult
	_, _, err := media.AddFast(ctx, r.Enrich, func(ctx context.Context) (int64, bool, error) {
		var err error
		result, err = r.Service.Add(ctx, AddRequest{IDs: named.ids, Hint: named.hint, CategoryID: categoryID, ProfileID: profile, Monitor: monitor, Fallback: named.fallback})
		return result.WorkID, result.Created, err
	})
	if err != nil {
		r.warn("book could not be added", external.ExternalID, err)
		return 0, false, err
	}
	r.Service.Reader.ForgetTitles(r.Service.Format.MediaType, categoryID)
	return result.WorkID, result.Created, nil
}

// pickCandidate chooses the first of the provider's top few with exactly the named title and, when an author is named,
// that author; with no author named, the one such hit of that title.
func pickCandidate(candidates []Candidate, info parsebook.Info) (Candidate, float64, bool) {
	wanted := map[string]bool{}
	for _, title := range append([]string{info.Title}, info.Titles...) {
		wanted[parsebook.CleanTitle(title)] = true
	}
	var named []Candidate
	for rank, candidate := range candidates {
		// With an author named, an exact title by that author needs no good rank: Audible lists book 1 eighth.
		if rank >= rankedWell && info.Author == "" {
			break
		}
		if slices.ContainsFunc(candidate.goesBy(), func(title string) bool {
			return wanted[parsebook.CleanTitle(title)] || wanted[parsebook.CleanTitle(trailingEdition.ReplaceAllString(title, ""))]
		}) {
			named = append(named, candidate)
		}
	}
	if len(named) == 0 && info.Author != "" {
		// Only a lone hit by the named author whose title continues as a subtitle ("Title: Subtitle") is the book.
		for rank, candidate := range candidates {
			if rank < rankedWell && wanted[parsebook.CleanTitle(subtitleHead.Split(candidate.Title, 2)[0])] &&
				candidate.namesAuthor(info.Author) {
				named = append(named, candidate)
			}
		}
		if len(named) == 1 {
			return named[0], model.FolderLooseMatch, true
		}
		named = nil
		// "Series and the Title": the provider's title is the folder's last words, by the author the folder names.
		var seriesPrefixed []Candidate
		for rank, candidate := range candidates {
			if rank < rankedWell && candidate.namesAuthor(info.Author) && endsTheTitle(candidate.Title, info.Title) {
				seriesPrefixed = append(seriesPrefixed, candidate)
			}
		}
		if len(seriesPrefixed) == 1 {
			return seriesPrefixed[0], model.FolderLooseMatch, true
		}
	}
	if info.Author == "" {
		if len(named) == 1 {
			return named[0], model.FolderLooseMatch, true
		}
		return Candidate{}, 0, false
	}
	var byAuthor []Candidate
	for _, candidate := range named {
		if candidate.namesAuthor(info.Author) {
			byAuthor = append(byAuthor, candidate)
		}
	}
	if len(byAuthor) > 0 {
		return knownOne(byAuthor, info), model.FolderExactMatch, true
	}
	// A name in another script (Liu Cixin, 刘慈欣) cannot be compared with the folder's, so the title alone speaks.
	var unreadable []Candidate
	for _, candidate := range named {
		if candidate.Author != "" && !hasLatinLetter(candidate.Author) {
			unreadable = append(unreadable, candidate)
		}
	}
	if len(unreadable) > 0 && len(unreadable) == len(named) {
		return unreadable[0], model.FolderLooseMatch, true
	}
	return Candidate{}, 0, false
}

// namesAuthor says the folder's author is one of the book's authors: a book by two is found under either.
func (c Candidate) namesAuthor(wanted string) bool {
	spaced := " " + parsebook.CleanTitle(wanted) + " "
	for _, name := range append([]string{c.Author}, c.CoAuthors...) {
		if parsebook.NamesAuthor(spaced, name) || parsebook.AuthorKey(name) == parsebook.AuthorKey(wanted) {
			return true
		}
	}
	return false
}

// makerOf is the author a book is compared by: the folder's own name for one where a list or the source names it a co-author.
func (r Resolver) makerOf(c Candidate, info parsebook.Info) string {
	if slices.Contains(c.CoAuthors, info.Author) {
		return info.Author
	}
	return c.Author
}

func othersThanFirst(names []string) []string {
	if len(names) < 2 {
		return nil
	}
	return names[1:]
}

// trailingEdition is a provider's "(Korean Edition)" or "(The Three-Body Problem Series Book 2)" after a title.
var subtitleHead = regexp.MustCompile(`:\s|\s\(|\s-\s`)

var trailingEdition = regexp.MustCompile(`\s*\([^)]*\)\s*$`)

func hasLatinLetter(name string) bool {
	return strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Latin, r) })
}

// identifications are the hits a person picks from in Review, the provider's own ranking kept.
func (r Resolver) identifications(candidates []Candidate, reading string) []model.Identification {
	out := make([]model.Identification, 0, len(candidates))
	for rank, candidate := range candidates {
		provider, externalID := r.Service.Format.CandidateID(candidate.IDs)
		if externalID == "" {
			continue
		}
		detail := shownAs(candidate.Title, candidate.Author, reading)
		out = append(out, model.Identification{
			Strategy:   "parse",
			ExternalID: &model.ExternalID{Provider: provider, ExternalID: externalID, Confidence: 1 - 0.05*float64(rank)},
			Precedence: model.PrecedenceSearched,
			Confidence: max(0.1, 0.6-0.05*float64(rank)),
			Evidence:   model.ExternalID{Title: detail, Date: model.YearDate(candidate.Year), Picture: candidate.Cover}.Evidence(),
		})
	}
	return out
}

// fitted are the hits a person picks from, each scored for the clear-lead rule. A title only the file's own metadata
// gave, and an id of the file's own that named nothing, speak against every hit. A book's year is the edition's, so none
// is compared.
func (r Resolver) fitted(f found, info parsebook.Info, ids IDs) []model.Identification {
	out := r.identifications(f.candidates, f.reading)
	claim := match.Facts{Titles: nameReadings(info), Maker: info.Author}
	next := 0
	for _, candidate := range f.candidates {
		if _, externalID := r.Service.Format.CandidateID(candidate.IDs); externalID == "" {
			continue
		}
		out[next].Fit = match.Fit(claim, match.Facts{Titles: append(candidate.goesBy(), trailingEdition.ReplaceAllString(candidate.Title, "")), Maker: r.makerOf(candidate, info)})
		switch {
		case f.unbacked:
			out[next].Fit.Contradiction = "embedded"
		case !ids.Empty():
			out[next].Fit.Contradiction = "id"
		case candidate.runsOtherwise(info):
			out[next].Fit.Contradiction = "runtime"
		}
		next++
	}
	return out
}

// CandidateID is the one id a found book is named by to a person and back: Audible's for a reading, else Open
// Library's, else Google's.
func (f Format) CandidateID(ids IDs) (provider, externalID string) {
	switch {
	case ids.ASIN != "" && f.ByFolder:
		return ProviderAudible, ids.ASIN
	case ids.OpenLibrary != "":
		return f.Provider(ProviderOpenLibrary), ids.OpenLibrary
	case ids.GoogleBooks != "":
		return f.Provider(ProviderGoogleBooks), ids.GoogleBooks
	case ids.ISBN != "":
		return f.Provider(ProviderISBN), ids.ISBN
	case ids.Hardcover != "":
		return f.Provider(ProviderHardcover), ids.Hardcover
	case ids.ITunes != "":
		return f.Provider(ProviderITunes), ids.ITunes
	case ids.FantLab != "":
		return f.Provider(ProviderFantLab), ids.FantLab
	case ids.DNB != "":
		return f.Provider(ProviderDNB), ids.DNB
	case ids.BookBrainz != "":
		return f.Provider(ProviderBookBrainz), ids.BookBrainz
	case ids.MusicBrainz != "" && f.ByFolder:
		return f.Provider(ProviderMusicBrainz), ids.MusicBrainz
	}
	return "", ""
}

// NamedIDs reads a book a person named by provider and id; the format's own keys and the plain ones are both taken.
func (f Format) NamedIDs(provider, externalID string) (IDs, bool) {
	externalID = strings.TrimSpace(externalID)
	base := strings.TrimSuffix(provider, ":"+f.MediaType)
	switch base {
	case ProviderAudible:
		return IDs{ASIN: strings.ToUpper(externalID)}, externalID != "" && f.ByFolder
	case ProviderOpenLibrary:
		return IDs{OpenLibrary: externalID}, strings.HasPrefix(externalID, "OL") && strings.HasSuffix(externalID, "W")
	case ProviderGoogleBooks:
		return IDs{GoogleBooks: externalID}, externalID != ""
	case ProviderHardcover:
		return IDs{Hardcover: externalID}, externalID != ""
	case ProviderGoodreads:
		return IDs{Goodreads: externalID}, externalID != ""
	case ProviderITunes:
		return IDs{ITunes: externalID}, externalID != "" && f.ByFolder
	case ProviderFantLab:
		return IDs{FantLab: externalID}, externalID != ""
	case ProviderDNB:
		return IDs{DNB: externalID}, externalID != ""
	case ProviderBookBrainz:
		return IDs{BookBrainz: externalID}, externalID != ""
	case ProviderMusicBrainz:
		return IDs{MusicBrainz: strings.ToLower(externalID)}, f.ByFolder && uuidPattern.MatchString(externalID)
	case ProviderISBN:
		isbn := strings.ReplaceAll(externalID, "-", "")
		return IDs{ISBN: isbn}, len(isbn) == 13
	}
	return IDs{}, false
}

// endsTheTitle says the candidate's title, of at least two words, is the last words of the longer title a folder gives.
func endsTheTitle(candidate, folder string) bool {
	short, long := strings.Fields(parsebook.CleanTitle(candidate)), strings.Fields(parsebook.CleanTitle(folder))
	return len(short) >= 2 && len(short) < len(long) && slices.Equal(long[len(long)-len(short):], short)
}
