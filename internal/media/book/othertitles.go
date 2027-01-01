package book

import (
	"context"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
)

// otherTitlesAsked is how many of an author's works are read: one request, the most published first.
const otherTitlesAsked = 100

// seriesNouns turn a series' name into what its bundle is listed as.
var seriesNouns = []string{"", " series", " saga", " cycle", " chronicles", " trilogy", " collection", " omnibus"}

// keepOtherTitles stores what else the book's author and series have, so a search for this book refuses those without
// the library holding them. A source that does not answer keeps what it said before.
func (s Service) keepOtherTitles(ctx context.Context, categoryID, workID int64, book Book) error {
	order := s.order(categoryID)
	var series []string
	if book.Series != nil {
		series = append(series, book.Series.Name)
	}
	if s.SeriesTitles != nil && slices.Contains(order, settings.SourceWikidata) {
		titles, names, err := s.seriesTitles(ctx, book)
		switch {
		case err != nil:
			s.warn(sourceWikidata, book.IDs.OpenLibrary, err)
		case len(names)+len(series) > 0:
			series = append(series, names...)
			if err := s.Series.SetOtherTitles(ctx, s.Clock.Now(), workID, settings.SourceWikidata, otherThan(book, series, titles)); err != nil {
				return err
			}
		}
	}
	authors := book.Authors()
	if s.OpenLibrary == nil || len(authors) == 0 || !slices.Contains(order, settings.BookSourceOpenLibrary) {
		return nil
	}
	docs, err := s.OpenLibrary.ByAuthor(ctx, authors[0], otherTitlesAsked)
	if err != nil {
		s.warn(settings.BookSourceOpenLibrary, book.IDs.OpenLibrary, err)
		return nil
	}
	var titles []string
	writer := PersonKey(authors[0])
	for _, doc := range docs {
		if doc.WorkID() != book.IDs.OpenLibrary && slices.ContainsFunc(doc.AuthorNames, func(name string) bool { return PersonKey(name) == writer }) {
			titles = append(titles, doc.Title)
		}
	}
	return s.Series.SetOtherTitles(ctx, s.Clock.Now(), workID, settings.BookSourceOpenLibrary, otherThan(book, series, titles))
}

// seriesTitles are the other members of the book's series and the series' names.
func (s Service) seriesTitles(ctx context.Context, book Book) (titles, names []string, err error) {
	members, err := s.SeriesTitles.BookSeries(ctx, []string{book.IDs.OpenLibrary})
	if err == nil && len(members) == 0 && book.Series != nil {
		members, err = s.SeriesTitles.BookSeriesNamed(ctx, book.Series.Name)
	}
	for _, member := range members {
		names = append(names, member.SeriesName)
		if !slices.Contains(member.OpenLibrary, book.IDs.OpenLibrary) {
			titles = append(titles, member.Title)
		}
	}
	return titles, names, err
}

// otherThan drops what is the book itself or its series as a whole ("(Title Cycle 1)" annotates a right release).
func otherThan(book Book, series, titles []string) []string {
	own := map[string]bool{}
	for _, title := range append([]string{book.Title}, book.Aliases...) {
		own[foldTitle(title)] = true
	}
	for _, name := range series {
		for _, noun := range seriesNouns {
			own[foldTitle(name+noun)] = true
		}
	}
	kept := []string{}
	for _, title := range titles {
		title = strings.Join(strings.Fields(title), " ")
		if folded := foldTitle(title); folded != "" && !own[folded] {
			own[folded] = true
			kept = append(kept, title)
		}
	}
	return kept
}
