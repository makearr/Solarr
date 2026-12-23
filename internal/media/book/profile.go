package book

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
)

const (
	// maxOtherWorks bounds the books an author's page lists beside the ones the library holds.
	maxOtherWorks = 500
	// authorPageSize and maxAuthorPages bound how much of a keyed author's bibliography one look reads.
	authorPageSize = 100
	maxAuthorPages = 20
)

// AuthorWorks is a book type's part of an author's page: the author's other books at Open Library.
type AuthorWorks struct {
	Format Format
	People library.People
	Reader library.SeriesReader
	Source interface {
		ByAuthor(ctx context.Context, author string, limit int) ([]openlibrary.Doc, error)
		ByAuthorKey(ctx context.Context, authorID string, limit, offset int) ([]openlibrary.Doc, int, error)
	}
	// Hardcover lists the author's books as a second source beside Open Library; nil lists none.
	Hardcover interface {
		AuthorBooks(ctx context.Context, name string, limit int) ([]hardcover.AuthorBook, error)
	}
	// Wikidata lists the works credited to an author item (P50) as a third source; nil lists none.
	Wikidata interface {
		AuthorBooks(ctx context.Context, authorQID string, limit int) ([]wikidata.AuthorBook, error)
	}
	// Languages are the languages a library prefers (ISO 639-1); a translation into another is not one of the author's books there.
	Languages func(categoryID int64) []string
}

// authorQuery picks of an author's books those keep accepts (all when nil), at most limit (0: no bound); since stops
// reading a keyed bibliography, newest first, once it reaches books first published before that year.
type authorQuery struct {
	keep  func(openlibrary.Doc) bool
	limit int
	since int
	// learned, when set, receives the author's Open Library key read from the books found by name.
	learned *string
	// languages are the preferred ISO 639-1 codes; a book Open Library gives only other languages is a translation.
	languages []string
}

// isTranslation tells a book Open Library lists only in languages the library does not prefer.
func (q authorQuery) isTranslation(doc openlibrary.Doc) bool {
	if len(q.languages) == 0 || len(doc.Languages) == 0 {
		return false
	}
	return !slices.ContainsFunc(doc.Languages, func(name string) bool { return slices.Contains(q.languages, languageCode(name)) })
}

// KnownFor implements media.Profiling: the author's books the library does not hold, newest first.
func (a AuthorWorks) KnownFor(ctx context.Context, personID, categoryID int64) ([]media.KnownFor, error) {
	if a.Source == nil {
		return nil, nil
	}
	person, err := a.People.Person(ctx, personID)
	if err != nil {
		return nil, err
	}
	key, err := a.authorKey(ctx, personID)
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	if titles, err := a.Reader.TitlesHeld(ctx, a.Format.MediaType, categoryID); err == nil {
		for _, one := range titles {
			held[foldTitle(one.Title)] = true
		}
	}
	var preferred []string
	if a.Languages != nil {
		preferred = a.Languages(categoryID)
	}
	others, learned, err := a.otherBooks(ctx, person.Name, key, held, preferred)
	if err != nil {
		return nil, err
	}
	if key == "" && learned != "" {
		// Paging by key finds more than a name search, and the key tells the author's ids elsewhere.
		_ = a.People.AddExternalID(ctx, personID, ProviderOpenLibraryAuthor, learned)
	}
	others = a.withHardcover(ctx, person.Name, held, others)
	return a.withWikidata(ctx, personID, held, others), nil
}

// withWikidata adds the books Wikidata credits to the author's item that the library does not hold and the list lacks.
func (a AuthorWorks) withWikidata(ctx context.Context, personID int64, held map[string]bool, others []media.KnownFor) []media.KnownFor {
	if a.Wikidata == nil {
		return others
	}
	qid, found, err := a.People.ExternalIDFor(ctx, personID, library.ProviderWikidata)
	if err != nil || !found {
		return others
	}
	listed, err := a.Wikidata.AuthorBooks(ctx, qid, maxOtherWorks)
	if err != nil {
		return others
	}
	known := map[string]bool{}
	for _, one := range others {
		known[foldTitle(one.Title)] = true
	}
	for _, one := range listed {
		title := foldTitle(one.Title)
		if title == "" || held[title] || known[title] || one.OpenLibrary == "" {
			continue
		}
		known[title] = true
		others = append(others, media.KnownFor{
			Provider: a.Format.Provider(ProviderOpenLibrary), ExternalID: one.OpenLibrary, Kind: a.Format.MediaType, Title: one.Title, Year: int64(one.Year), Role: RoleAuthor,
		})
	}
	slices.SortStableFunc(others, func(x, y media.KnownFor) int { return int(y.Year - x.Year) })
	return others
}

// withHardcover adds the books Hardcover lists for the author that the library does not hold and the list lacks; a
// provider that cannot answer leaves the list as it was.
func (a AuthorWorks) withHardcover(ctx context.Context, name string, held map[string]bool, others []media.KnownFor) []media.KnownFor {
	if a.Hardcover == nil {
		return others
	}
	listed, err := a.Hardcover.AuthorBooks(ctx, name, hardcoverBooksPerFollow)
	if err != nil {
		return others
	}
	known := map[string]bool{}
	for _, one := range others {
		known[foldTitle(one.Title)] = true
	}
	for _, one := range listed {
		title := foldTitle(one.Title)
		if title == "" || held[title] || known[title] {
			continue
		}
		known[title] = true
		others = append(others, media.KnownFor{
			Provider: a.Format.Provider(ProviderHardcover), ExternalID: strconv.FormatInt(one.ID, 10), Kind: a.Format.MediaType,
			Title: one.Title, Year: int64(one.Year), Role: RoleAuthor,
		})
	}
	slices.SortStableFunc(others, func(x, y media.KnownFor) int { return int(y.Year - x.Year) })
	return others
}

// authorKey is the person's Open Library author id, stored from a book's credits; empty for someone never credited so.
func (a AuthorWorks) authorKey(ctx context.Context, personID int64) (string, error) {
	key, _, err := a.People.ExternalIDFor(ctx, personID, ProviderOpenLibraryAuthor)
	return key, err
}

// writtenBy are the author's books at Open Library that the query picks, one per title: by the author's key when
// known, since a name is shared by several writers, else by the name among each book's authors.
func (a AuthorWorks) writtenBy(ctx context.Context, name, key string, query authorQuery) ([]openlibrary.Doc, error) {
	seen := map[string]bool{}
	var written []openlibrary.Doc
	add := func(doc openlibrary.Doc) {
		title := foldTitle(doc.Title)
		if title == "" || seen[title] || query.isTranslation(doc) || (query.keep != nil && !query.keep(doc)) {
			return
		}
		seen[title] = true
		written = append(written, doc)
	}
	if key == "" {
		docs, err := a.Source.ByAuthor(ctx, name, authorPageSize)
		if err != nil {
			return nil, err
		}
		writer := PersonKey(name)
		keys := map[string]int{}
		for _, doc := range docs {
			at := slices.IndexFunc(doc.AuthorNames, func(name string) bool { return PersonKey(name) == writer })
			if at < 0 {
				continue
			}
			if at < len(doc.AuthorKeys) {
				keys[doc.AuthorKeys[at]]++
			}
			add(doc)
		}
		if query.learned != nil && len(keys) == 1 {
			for key := range keys {
				*query.learned = key
			}
		}
		return written, nil
	}
	for page := range maxAuthorPages {
		docs, found, err := a.Source.ByAuthorKey(ctx, key, authorPageSize, page*authorPageSize)
		if err != nil {
			return nil, err
		}
		older := false
		for _, doc := range docs {
			if query.limit > 0 && len(written) >= query.limit {
				break
			}
			older = older || (query.since > 0 && doc.FirstPublishYear > 0 && doc.FirstPublishYear < query.since)
			add(doc)
		}
		if older || len(docs) == 0 || (query.limit > 0 && len(written) >= query.limit) || (page+1)*authorPageSize >= found {
			break
		}
	}
	return written, nil
}

// otherBooks are the author's books Open Library lists that held does not hold, newest first.
func (a AuthorWorks) otherBooks(ctx context.Context, name, key string, held map[string]bool, languages []string) ([]media.KnownFor, string, error) {
	var learned string
	docs, err := a.writtenBy(ctx, name, key, authorQuery{keep: func(doc openlibrary.Doc) bool { return !held[foldTitle(doc.Title)] }, limit: maxOtherWorks, languages: languages, learned: &learned})
	if err != nil {
		return nil, "", err
	}
	var others []media.KnownFor
	for _, doc := range docs {
		others = append(others, media.KnownFor{
			Provider: ProviderOpenLibrary, ExternalID: doc.WorkID(), Kind: a.Format.MediaType, Title: doc.Title,
			Year: int64(doc.FirstPublishYear), PosterURL: openlibrary.CoverURL(doc.CoverID), Role: RoleAuthor,
		})
	}
	slices.SortStableFunc(others, func(x, y media.KnownFor) int { return int(y.Year - x.Year) })
	if len(others) > maxOtherWorks {
		others = others[:maxOtherWorks]
	}
	return others, learned, nil
}

// trailingParenthetical is a subtitle or note in brackets at the end of a title.
var trailingParenthetical = regexp.MustCompile(`\s*\([^)]*\)\s*$`)

// typographicQuotes are the curly quotes and apostrophes, spelled the plain way.
var typographicQuotes = strings.NewReplacer("\u2019", "'", "\u2018", "'", "\u201c", `"`, "\u201d", `"`)

// foldTitle is a title's letters and digits without a trailing bracketed note, so "Dune!" and "dune", "X (Y)" and "X",
// and a curly and a plain apostrophe are one.
func foldTitle(title string) string {
	title = typographicQuotes.Replace(title)
	if bare := trailingParenthetical.ReplaceAllString(title, ""); bare != "" {
		title = bare
	}
	return titlekey.Fold(title, titlekey.Compact)
}
