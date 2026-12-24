package wikidata

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// imdbPattern is an IMDb title id, the only shape that reaches a query.
var imdbPattern = regexp.MustCompile(`^tt[0-9]{7,10}$`)

// WorkIDs are the ids other providers know a series or a film by, as Wikidata's item records them.
type WorkIDs struct {
	QID                string
	TVDB, TMDB, TVmaze int64
	IMDb               string
	AniList            []int64
	// OpenLibrary is a book's work id, Goodreads its work id, GoogleBooks a volume id, ISBN an ISBN-13 of it.
	OpenLibrary, Goodreads, GoogleBooks, ISBN string
}

// SeriesIDs answers the ids Wikidata records for the series TheTVDB's id names, else TMDB's, else IMDb's; false when no
// one item answers, for an id two items claim says nothing.
func (f Fetcher) SeriesIDs(ctx context.Context, known WorkIDs) (WorkIDs, bool, error) {
	var match string
	switch {
	case known.TVDB > 0:
		match = `?item wdt:P4835 ` + strconv.Quote(strconv.FormatInt(known.TVDB, 10)) + ` .`
	case known.TMDB > 0:
		match = `?item wdt:P4983 ` + strconv.Quote(strconv.FormatInt(known.TMDB, 10)) + ` .`
	case imdbPattern.MatchString(known.IMDb):
		match = `?item wdt:P345 ` + strconv.Quote(known.IMDb) + ` .`
	default:
		return WorkIDs{}, false, nil
	}
	return f.itemIDs(ctx, match, `OPTIONAL { ?item wdt:P4835 ?tvdb } OPTIONAL { ?item wdt:P4983 ?tmdb } OPTIONAL { ?item wdt:P345 ?imdb }
  OPTIONAL { ?item wdt:P8600 ?tvmaze } OPTIONAL { ?item wdt:P8729 ?anilist }`)
}

// MovieIDs answers the ids Wikidata records for the film TMDB's id names, else IMDb's.
func (f Fetcher) MovieIDs(ctx context.Context, tmdb int64, imdb string) (WorkIDs, bool, error) {
	var match string
	switch {
	case tmdb > 0:
		match = `?item wdt:P4947 ` + strconv.Quote(strconv.FormatInt(tmdb, 10)) + ` .`
	case imdbPattern.MatchString(imdb):
		match = `?item wdt:P345 ` + strconv.Quote(imdb) + ` .`
	default:
		return WorkIDs{}, false, nil
	}
	return f.itemIDs(ctx, match, `OPTIONAL { ?item wdt:P4947 ?tmdb } OPTIONAL { ?item wdt:P345 ?imdb }`)
}

func (f Fetcher) itemIDs(ctx context.Context, match, optional string) (WorkIDs, bool, error) {
	rows, err := f.sparql(ctx, `SELECT ?item ?tvdb ?tmdb ?imdb ?tvmaze ?anilist WHERE { `+match+` `+optional+` } LIMIT 50`)
	if err != nil || len(rows) == 0 {
		return WorkIDs{}, false, err
	}
	var ids WorkIDs
	for _, row := range rows {
		qid := qidOf(row["item"].Value)
		switch {
		case ids.QID == "":
			ids.QID = qid
		case ids.QID != qid:
			return WorkIDs{}, false, nil
		}
		// An item with two values of one id is ambiguous about it: the first is kept, as Wikidata ranks it.
		if value, err := strconv.ParseInt(row["tvdb"].Value, 10, 64); err == nil && ids.TVDB == 0 {
			ids.TVDB = value
		}
		if value, err := strconv.ParseInt(row["tmdb"].Value, 10, 64); err == nil && ids.TMDB == 0 {
			ids.TMDB = value
		}
		if value, err := strconv.ParseInt(row["tvmaze"].Value, 10, 64); err == nil && ids.TVmaze == 0 {
			ids.TVmaze = value
		}
		if value := row["imdb"].Value; imdbPattern.MatchString(value) && ids.IMDb == "" {
			ids.IMDb = value
		}
		if value, err := strconv.ParseInt(row["anilist"].Value, 10, 64); err == nil && !slices.Contains(ids.AniList, value) {
			ids.AniList = append(ids.AniList, value)
		}
	}
	return ids, ids.QID != "", nil
}

// isbnPattern is an ISBN-13 or ISBN-10 without hyphens, the only shapes that reach a query.
var isbnPattern = regexp.MustCompile(`^(?:[0-9]{13}|[0-9]{9}[0-9X])$`)

// BookIDsByISBN answers the ids of the work an ISBN names: an edition item (P212 or P957) stands for its work (P629)
// when it records one. False when no item has the ISBN or two different works do.
func (f Fetcher) BookIDsByISBN(ctx context.Context, isbn string) (WorkIDs, bool, error) {
	if isbn = normalISBN(isbn); !isbnPattern.MatchString(isbn) {
		return WorkIDs{}, false, nil
	}
	property := "wdt:P957"
	if len(isbn) == 13 {
		property = "wdt:P212"
	}
	rows, err := f.sparql(ctx, `SELECT ?item ?work ?openLibrary ?workOpenLibrary WHERE { VALUES ?isbn { `+strings.Join(isbnSpellings(isbn), " ")+` } ?item `+property+` ?isbn .
  OPTIONAL { ?item wdt:P629 ?work . OPTIONAL { ?work wdt:P648 ?workOpenLibrary } } OPTIONAL { ?item wdt:P648 ?openLibrary } } LIMIT 20`)
	if err != nil || len(rows) == 0 {
		return WorkIDs{}, false, err
	}
	var ids WorkIDs
	for _, row := range rows {
		qid := qidOf(row["item"].Value)
		if work := row["work"].Value; work != "" {
			qid = qidOf(work)
		}
		if !qidPattern.MatchString(qid) {
			return WorkIDs{}, false, nil
		}
		switch {
		case ids.QID == "":
			ids.QID = qid
		case ids.QID != qid:
			return WorkIDs{}, false, nil
		}
		for _, id := range []string{row["workOpenLibrary"].Value, row["openLibrary"].Value} {
			if openLibraryWorkPattern.MatchString(id) && ids.OpenLibrary == "" {
				ids.OpenLibrary = id
			}
		}
	}
	return ids, true, nil
}

// isbnSpellings are the ways Wikidata may write a bare ISBN, quoted: it keeps the hyphens, and where they stand depends on
// the publisher, so every place they can stand is asked.
func isbnSpellings(isbn string) []string {
	spellings := []string{strconv.Quote(isbn)}
	prefix, digits, check := isbn[:len(isbn)-10], isbn[len(isbn)-10:len(isbn)-1], isbn[len(isbn)-1:]
	if prefix != "" {
		prefix += "-"
	}
	for group := 1; group <= 5; group++ {
		for publisher := group + 1; publisher < len(digits); publisher++ {
			spellings = append(spellings, strconv.Quote(prefix+digits[:group]+"-"+digits[group:publisher]+"-"+digits[publisher:]+"-"+check))
		}
	}
	return spellings
}

func normalISBN(isbn string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(isbn, "-", ""), " ", ""))
}
