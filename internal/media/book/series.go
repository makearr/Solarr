package book

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
)

// SeriesSource answers every book of each series one of the Open Library works is part of.
type SeriesSource interface {
	BookSeries(ctx context.Context, openLibraryIDs []string) ([]wikidata.SeriesBook, error)
	// BookSeriesNamed lists a series by its name, for books that carry no Open Library id.
	BookSeriesNamed(ctx context.Context, name string) ([]wikidata.SeriesBook, error)
}

// ListedBook is a book of a series a book provider lists, with its place in the series.
type ListedBook struct {
	ID       string
	Title    string
	Year     int
	Position float64
	// Language is its ISO 639-1 code, empty when the provider states none.
	Language string
	// Provider names the lister's own id kind (ProviderAudible, ...); empty is Hardcover.
	Provider string
}

// SeriesLister is a provider that lists the books of a series by its name (Hardcover, once a key is configured).
type SeriesLister interface {
	ListSeries(ctx context.Context, name string) ([]ListedBook, error)
}

// TitleReader answers a work's title.
type TitleReader interface {
	TitleOf(ctx context.Context, workID int64) (string, error)
}

// SeriesBooks is a book format's part of a series collection: the series' books Wikidata (always) and the book provider
// (when it has a key) list that the library lacks, and monitoring the series, which adds them.
type SeriesBooks struct {
	Franchises library.Franchises
	Reader     library.SeriesReader
	Source     SeriesSource
	// Lister and Titles are optional: without a Lister only Wikidata's list is used, without Titles a held book is told from a listed one by its ids alone.
	Lister SeriesLister
	// MoreListers are further providers' lists of the same series (Audible), read like Lister.
	MoreListers []SeriesLister
	Titles      TitleReader
	Catalog     Catalog
	// Languages are the languages the collection's library prefers (ISO 639-1); a book in another is not part of the
	// series there. nil keeps every language, as does a book that states none.
	Languages func(categoryID int64) []string
}

var _ media.Franchising = SeriesBooks{}

// seriesMember is one book of the whole series, held or not, with the id it can be added by.
type seriesMember struct {
	title      string
	year       int
	ordinal    float64
	provider   string
	externalID string
	held       bool
	// language is the book's ISO 639-1 code, empty when the provider states none.
	language string
}

// MissingFranchiseMembers implements media.Franchising: the books of the collection's series, in series order, that the
// library holds under none of their ids and a person did not exclude.
func (s SeriesBooks) MissingFranchiseMembers(ctx context.Context, _, franchiseID int64) ([]media.FranchiseMember, error) {
	members, err := s.members(ctx, franchiseID)
	if err != nil {
		return nil, err
	}
	missing := []media.FranchiseMember{}
	for _, member := range members {
		if member.held || member.externalID == "" {
			continue
		}
		missing = append(missing, media.FranchiseMember{Title: member.title, Year: member.year, Provider: member.provider, ExternalID: member.externalID})
	}
	return missing, nil
}

// members is the whole series of a collection in series order: Wikidata's books, completed by the book provider's list
// where it has a book Wikidata lacks or one without an Open Library id.
func (s SeriesBooks) members(ctx context.Context, franchiseID int64) ([]seriesMember, error) {
	row, err := s.Franchises.Get(ctx, franchiseID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, media.ErrNoFranchise
	}
	if err != nil {
		return nil, err
	}
	service := s.Catalog.Service
	wanted := s.wantedLanguage(ctx, franchiseID)
	heldTitles := s.heldTitles(ctx, row.ID)
	isHeld := func(title string, ids IDs) bool {
		_, held := service.WorkByIDs(ctx, ids)
		return held || service.IsExcluded(ctx, ids) || heldTitles[foldTitle(title)]
	}
	books, err := s.seriesOf(ctx, row)
	if err != nil {
		return nil, err
	}
	var members []seriesMember
	for _, book := range books {
		if !wanted(book.Languages...) {
			continue
		}
		member := seriesMember{title: book.Title, year: book.Year, ordinal: ordinal(book.Ordinal)}
		if len(book.Languages) > 0 {
			member.language = book.Languages[0]
		}
		if len(book.OpenLibrary) > 0 {
			member.provider, member.externalID = service.Format.Provider(ProviderOpenLibrary), book.OpenLibrary[0]
		}
		member.held = heldTitles[foldTitle(book.Title)] || slices.ContainsFunc(book.OpenLibrary, func(id string) bool { return isHeld(book.Title, IDs{OpenLibrary: id}) })
		members = append(members, member)
	}
	listers := slices.DeleteFunc(append([]SeriesLister{s.Lister}, s.MoreListers...), func(lister SeriesLister) bool { return lister == nil })
	for _, lister := range listers {
		listed, err := lister.ListSeries(ctx, row.Name)
		if err != nil {
			// A provider that cannot answer leaves the list as it was; the next look asks again.
			listed = nil
		}
		for _, book := range listed {
			if !wanted(book.Language) {
				continue
			}
			provider := cmp.Or(book.Provider, ProviderHardcover)
			ids := IDs{Hardcover: book.ID}
			if provider == ProviderAudible {
				ids = IDs{ASIN: book.ID}
			}
			at := slices.IndexFunc(members, func(member seriesMember) bool { return foldTitle(member.title) == foldTitle(book.Title) })
			if at >= 0 && members[at].externalID != "" {
				members[at].held = members[at].held || isHeld(book.Title, ids)
				continue
			}
			held := isHeld(book.Title, ids)
			if at >= 0 {
				members[at].provider, members[at].externalID = service.Format.Provider(provider), book.ID
				members[at].held = members[at].held || held
				continue
			}
			members = append(members, seriesMember{
				title: book.Title, year: book.Year, ordinal: ordinalOf(book.Position),
				provider: service.Format.Provider(provider), externalID: book.ID, held: held, language: book.Language,
			})
		}
	}
	s.joinHeld(ctx, row, members)
	members = foldTranslations(members, s.preferredLanguages(ctx, row.ID))
	slices.SortStableFunc(members, func(a, b seriesMember) int {
		return cmp.Or(cmp.Compare(a.ordinal, b.ordinal), cmp.Compare(a.year, b.year))
	})
	return members, nil
}

// joinHeld finds, for each book of the series, the work the library holds for it: by the provider's id, else by title and
// a lead person the collection already has. A held work outside the collection joins it, so a series is whole however
// each of its books was first identified.
func (s SeriesBooks) joinHeld(ctx context.Context, row library.FranchiseRow, members []seriesMember) {
	service := s.Catalog.Service
	if row.Kind != library.FranchiseKind {
		return
	}
	inside := map[int64]bool{}
	if held, err := s.Franchises.MembersOf(ctx, row.ID); err == nil {
		for _, workID := range held {
			inside[workID] = true
		}
	}
	for at := range members {
		member := &members[at]
		var workID int64
		var found bool
		switch member.provider {
		case service.Format.Provider(ProviderOpenLibrary):
			workID, found = service.WorkByIDs(ctx, IDs{OpenLibrary: member.externalID})
		case service.Format.Provider(ProviderHardcover):
			workID, found = service.WorkByIDs(ctx, IDs{Hardcover: member.externalID})
		case service.Format.Provider(ProviderAudible):
			workID, found = service.WorkByIDs(ctx, IDs{ASIN: member.externalID})
		}
		if !found {
			var err error
			if workID, found, err = s.Franchises.HeldByTitleAndLead(ctx, row.ID, service.Format.MediaType, member.title); err != nil {
				continue
			}
		}
		if !found {
			continue
		}
		member.held = true
		if !inside[workID] {
			if _, err := s.Franchises.Join(ctx, service.Format.MediaType, ProviderSeries, PersonKey(row.Name), row.Name, workID); err == nil {
				inside[workID] = true
			}
		}
	}
}

// wantedLanguage tells whether a book of the given languages belongs in the series of the collection's library: one that
// states none does, so does any when the library prefers none.
func (s SeriesBooks) wantedLanguage(ctx context.Context, franchiseID int64) func(languages ...string) bool {
	if s.Languages == nil {
		return func(...string) bool { return true }
	}
	place, err := s.Franchises.PlaceOf(ctx, franchiseID)
	if err != nil {
		return func(...string) bool { return true }
	}
	preferred := s.Languages(place.CategoryID)
	return func(languages ...string) bool {
		stated := slices.DeleteFunc(slices.Clone(languages), func(language string) bool { return language == "" })
		return len(preferred) == 0 || len(stated) == 0 || slices.ContainsFunc(stated, func(language string) bool { return slices.Contains(preferred, language) })
	}
}

// heldTitles are the folded titles of the books the collection holds.
func (s SeriesBooks) heldTitles(ctx context.Context, franchiseID int64) map[string]bool {
	titles := map[string]bool{}
	if s.Titles == nil {
		return titles
	}
	members, err := s.Franchises.MembersOf(ctx, franchiseID)
	if err != nil {
		return titles
	}
	for _, workID := range members {
		if title, err := s.Titles.TitleOf(ctx, workID); err == nil {
			titles[foldTitle(title)] = true
		}
	}
	return titles
}

// ordinalOf places a listed book by its position, one without a position after the numbered ones.
func ordinalOf(position float64) float64 {
	if position <= 0 {
		return 1e9
	}
	return position
}

// seriesOf lists the books of the collection's series, in series order: the series named like the collection when its
// books are in several, else the one most of them are in.
func (s SeriesBooks) seriesOf(ctx context.Context, row library.FranchiseRow) ([]wikidata.SeriesBook, error) {
	if s.Source == nil {
		return nil, nil
	}
	members, err := s.Franchises.MembersOf(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	provider := s.Catalog.Service.Format.Provider(ProviderOpenLibrary)
	var held []string
	for _, workID := range members {
		if ids, err := s.Reader.ProviderIDs(ctx, workID); err == nil && ids[provider] != "" {
			held = append(held, ids[provider])
		}
	}
	books, err := s.Source.BookSeries(ctx, held)
	if err == nil && len(books) == 0 {
		books, err = s.Source.BookSeriesNamed(ctx, row.Name)
	}
	if err != nil || len(books) == 0 {
		return nil, err
	}
	chosen, _, _ := chooseSeries(books, held, row.Name)
	books = slices.DeleteFunc(books, func(book wikidata.SeriesBook) bool { return book.SeriesQID != chosen })
	slices.SortStableFunc(books, func(a, b wikidata.SeriesBook) int {
		return cmp.Or(cmp.Compare(ordinal(a.Ordinal), ordinal(b.Ordinal)), cmp.Compare(a.Year, b.Year))
	})
	return books, nil
}

// chooseSeries picks a collection's series among those its held books are in: the one named like the collection, else
// the one most of them are in; it answers how many held books that series has and whether its name is the collection's.
func chooseSeries(books []wikidata.SeriesBook, held []string, name string) (qid string, inside int, named bool) {
	count := map[string]int{}
	for _, book := range books {
		if slices.ContainsFunc(book.OpenLibrary, func(id string) bool { return slices.Contains(held, id) }) {
			count[book.SeriesQID]++
		}
		if foldTitle(book.SeriesName) == foldTitle(name) {
			qid, named = book.SeriesQID, true
		}
	}
	if qid == "" {
		for candidate, n := range count {
			if qid == "" || n > count[qid] || (n == count[qid] && candidate < qid) {
				qid = candidate
			}
		}
	}
	return qid, count[qid], named
}

// ordinal places a book by its number in the series, one without a number after the numbered ones.
func ordinal(value string) float64 {
	if number, err := strconv.ParseFloat(value, 64); err == nil {
		return number
	}
	return 1e9
}

// FranchiseFacts implements media.Franchising: Wikidata has no series covers, so a series shows its first book's; the
// count is how many books the whole series has, held or not, which is what the collection page measures what it holds against.
func (s SeriesBooks) FranchiseFacts(ctx context.Context, franchises []media.FranchiseRef) map[int64]media.FranchiseFact {
	found := map[int64]media.FranchiseFact{}
	for _, franchise := range franchises {
		members, err := s.members(ctx, franchise.ID)
		if err != nil {
			found[franchise.ID] = media.FranchiseFact{Failed: true}
			continue
		}
		if len(members) > 0 {
			found[franchise.ID] = media.FranchiseFact{Total: len(members)}
		}
	}
	return found
}

// MonitorFranchise implements media.Franchising: monitoring a series adds its missing books, monitored, never past an
// exclusion, and answers how many.
func (s SeriesBooks) MonitorFranchise(ctx context.Context, categoryID, franchiseID int64, monitored bool) (int, error) {
	added := 0
	if monitored {
		missing, err := s.MissingFranchiseMembers(ctx, categoryID, franchiseID)
		if err != nil {
			return 0, err
		}
		catalog := works.Catalog{Source: catalogSource{s.Catalog.Service}, Categories: s.Catalog.Categories, DefaultProfileID: s.Catalog.DefaultProfileID}
		for _, member := range missing {
			if media.AddBudgetReached(ctx, added) {
				break
			}
			if _, err := catalog.AddWork(ctx, media.AddRequest{
				CategoryID: categoryID, Kind: s.Catalog.Service.Format.MediaType, Provider: member.Provider, ExternalID: member.ExternalID, Monitored: true,
				Fallback: &media.Fallback{Title: member.Title, Year: member.Year},
			}); err != nil {
				return added, err
			}
			added++
		}
	}
	return added, s.Franchises.SetMonitored(ctx, franchiseID, monitored, 0)
}

// AudibleSeries lists a series' books from Audible's catalog: the products whose series is named like the collection.
type AudibleSeries struct{ Source AudibleSource }

// ListSeries implements SeriesLister.
func (a AudibleSeries) ListSeries(ctx context.Context, name string) ([]ListedBook, error) {
	if a.Source == nil {
		return nil, nil
	}
	products, err := a.Source.Search(ctx, name, "", seriesSearchLimit)
	if err != nil {
		return nil, err
	}
	var listed []ListedBook
	for _, product := range products {
		for _, series := range product.Series {
			if foldTitle(series.Title) != foldTitle(name) {
				continue
			}
			position, _ := strconv.ParseFloat(series.Sequence, 64)
			year := 0
			if len(product.ReleaseDate) >= 4 {
				year, _ = strconv.Atoi(product.ReleaseDate[:4])
			}
			listed = append(listed, ListedBook{
				ID: product.ASIN, Title: product.Title, Year: year, Position: position, Language: languageCode(product.Language), Provider: ProviderAudible,
			})
			break
		}
	}
	return listed, nil
}

// seriesSearchLimit bounds how many catalog products one series lookup reads.
const seriesSearchLimit = 50

// preferredLanguages are the ISO 639-1 codes the collection's library prefers; none when it states no preference.
func (s SeriesBooks) preferredLanguages(ctx context.Context, franchiseID int64) []string {
	if s.Languages == nil {
		return nil
	}
	place, err := s.Franchises.PlaceOf(ctx, franchiseID)
	if err != nil {
		return nil
	}
	return s.Languages(place.CategoryID)
}

// foldTranslations drops a book in a language the library does not read, then keeps one member for each place in the series: a book held, else one in a preferred language, else
// the first listed; a translation of a part already listed is never a member of its own.
func foldTranslations(members []seriesMember, preferred []string) []seriesMember {
	rank := func(member seriesMember) int {
		switch {
		case member.held:
			return 0
		case slices.Contains(preferred, member.language):
			return 1
		case member.language == "" || member.language == "en":
			return 2
		}
		return 3
	}
	if len(preferred) > 0 {
		members = slices.DeleteFunc(slices.Clone(members), func(member seriesMember) bool {
			return !member.held && member.language != "" && !slices.Contains(preferred, member.language)
		})
	}
	best := map[float64]int{}
	for at, member := range members {
		if member.ordinal <= 0 || member.ordinal >= 1e9 {
			continue
		}
		if current, seen := best[member.ordinal]; !seen || rank(member) < rank(members[current]) {
			best[member.ordinal] = at
		}
	}
	kept := members[:0:0]
	for at, member := range members {
		if member.ordinal > 0 && member.ordinal < 1e9 && best[member.ordinal] != at {
			continue
		}
		kept = append(kept, member)
	}
	return kept
}
