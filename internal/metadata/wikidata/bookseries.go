package wikidata

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var openLibraryWorkPattern = regexp.MustCompile(`^OL[0-9]{1,12}W$`)

// SeriesBook is one book of a series Wikidata knows (P179), with the Open Library work ids (P648) it carries.
type SeriesBook struct {
	SeriesQID, SeriesName string
	QID, Title            string
	// OpenLibrary are its work ids, several where Open Library split a book; an edition's id is left out.
	OpenLibrary []string
	// Ordinal is the book's place in the series (P1545) as Wikidata writes it, "" when none is given.
	Ordinal string
	Year    int
	// Languages are the ISO 639-1 codes of the book's language (P407); none when Wikidata names none.
	Languages []string
}

// BookSeries answers every book of each series one of the Open Library works is part of, one per book and series.
func (f Fetcher) BookSeries(ctx context.Context, openLibraryIDs []string) ([]SeriesBook, error) {
	var valid []string
	for _, id := range openLibraryIDs {
		if openLibraryWorkPattern.MatchString(id) {
			valid = append(valid, `"`+id+`"`)
		}
	}
	if len(valid) == 0 {
		return nil, nil
	}
	rows, err := f.sparql(ctx, "SELECT DISTINCT ?series ?seriesLabel ?member ?memberLabel ?ol ?ordinal ?date ?lang WHERE { VALUES ?held { "+
		strings.Join(valid, " ")+" } ?book wdt:P648 ?held; wdt:P179 ?series. ?member p:P179 ?statement. ?statement ps:P179 ?series."+
		" OPTIONAL { ?statement pq:P1545 ?ordinal. } OPTIONAL { ?member wdt:P648 ?ol. } OPTIONAL { ?member wdt:P577 ?date. } OPTIONAL { ?member wdt:P407 ?language. ?language wdt:P218 ?lang. }"+
		` SERVICE wikibase:label { bd:serviceParam wikibase:language "en". } }`)
	if err != nil {
		return nil, err
	}
	return seriesBooks(rows), nil
}

// BookSeriesNamed answers every book of the book series Wikidata labels exactly name, for a library whose books carry
// no Open Library id to ask by; nothing when the name is not a plain label.
func (f Fetcher) BookSeriesNamed(ctx context.Context, name string) ([]SeriesBook, error) {
	if name == "" || strings.ContainsAny(name, "\"\\\n\r{}<>") {
		return nil, nil
	}
	rows, err := f.sparql(ctx, `SELECT DISTINCT ?series ?seriesLabel ?member ?memberLabel ?ol ?ordinal ?date ?lang WHERE { ?series rdfs:label "`+name+`"@en; wdt:P31/wdt:P279* wd:Q277759.`+
		" ?member p:P179 ?statement. ?statement ps:P179 ?series."+
		" OPTIONAL { ?statement pq:P1545 ?ordinal. } OPTIONAL { ?member wdt:P648 ?ol. } OPTIONAL { ?member wdt:P577 ?date. } OPTIONAL { ?member wdt:P407 ?language. ?language wdt:P218 ?lang. }"+
		` SERVICE wikibase:label { bd:serviceParam wikibase:language "en". } }`)
	if err != nil {
		return nil, err
	}
	return seriesBooks(rows), nil
}

func seriesBooks(rows []map[string]struct {
	Value string `json:"value"`
}) []SeriesBook {
	at := map[string]int{}
	var books []SeriesBook
	for _, row := range rows {
		series, member, title := qidOf(row["series"].Value), qidOf(row["member"].Value), row["memberLabel"].Value
		if title == "" || title == member {
			continue
		}
		key := series + "/" + member
		index, seen := at[key]
		if !seen {
			index = len(books)
			at[key] = index
			books = append(books, SeriesBook{SeriesQID: series, SeriesName: row["seriesLabel"].Value, QID: member, Title: title, Ordinal: row["ordinal"].Value})
		}
		book := &books[index]
		if id := row["ol"].Value; openLibraryWorkPattern.MatchString(id) && !slices.Contains(book.OpenLibrary, id) {
			book.OpenLibrary = append(book.OpenLibrary, id)
		}
		if lang := row["lang"].Value; lang != "" && !slices.Contains(book.Languages, lang) {
			book.Languages = append(book.Languages, lang)
		}
		if date := row["date"].Value; len(date) >= 4 {
			if year, err := strconv.Atoi(date[:4]); err == nil && (book.Year == 0 || year < book.Year) {
				book.Year = year
			}
		}
	}
	return books
}

// AuthorBook is one written work Wikidata credits to an author (P50).
type AuthorBook struct {
	QID, Title string
	Year       int
	// OpenLibrary is its work id (P648), empty when Wikidata has none.
	OpenLibrary string
}

var itemPattern = regexp.MustCompile(`^Q[0-9]{1,12}$`)

// AuthorBooks lists the works Wikidata credits to the author item, at most limit; an unlabelled item is left out.
func (f Fetcher) AuthorBooks(ctx context.Context, authorQID string, limit int) ([]AuthorBook, error) {
	if !itemPattern.MatchString(authorQID) || limit <= 0 {
		return nil, nil
	}
	rows, err := f.sparql(ctx, "SELECT DISTINCT ?book ?bookLabel ?ol ?date WHERE { ?book wdt:P50 wd:"+authorQID+"; wdt:P31/wdt:P279* wd:Q47461344."+
		" OPTIONAL { ?book wdt:P648 ?ol. } OPTIONAL { ?book wdt:P577 ?date. }"+
		` SERVICE wikibase:label { bd:serviceParam wikibase:language "en". } } LIMIT `+strconv.Itoa(limit))
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	var books []AuthorBook
	for _, row := range rows {
		qid, title := qidOf(row["book"].Value), row["bookLabel"].Value
		if title == "" || title == qid {
			continue
		}
		index, seen := at[qid]
		if !seen {
			index = len(books)
			at[qid] = index
			books = append(books, AuthorBook{QID: qid, Title: title})
		}
		book := &books[index]
		if id := row["ol"].Value; book.OpenLibrary == "" && openLibraryWorkPattern.MatchString(id) {
			book.OpenLibrary = id
		}
		if date := row["date"].Value; len(date) >= 4 {
			if year, err := strconv.Atoi(date[:4]); err == nil && (book.Year == 0 || year < book.Year) {
				book.Year = year
			}
		}
	}
	return books, nil
}
