package wikidata

import (
	"context"
	"strconv"
)

// PersonSeries is a television series Wikidata lists a person in the cast of.
type PersonSeries struct {
	Title string
	Year  int
	// TMDB and TVDB are the ids the item records, zero when it records none.
	TMDB, TVDB int64
}

// PersonSeries lists the series whose cast (P161) holds the person item; a series with neither id is left out, as
// nothing could add it.
func (f Fetcher) PersonSeries(ctx context.Context, personQID string) ([]PersonSeries, error) {
	if !itemPattern.MatchString(personQID) {
		return nil, nil
	}
	rows, err := f.sparql(ctx, "SELECT ?s ?sLabel ?tmdb ?tvdb ?date WHERE { ?s wdt:P161 wd:"+personQID+"; wdt:P31/wdt:P279* wd:Q5398426."+
		" OPTIONAL { ?s wdt:P4983 ?tmdb. } OPTIONAL { ?s wdt:P4835 ?tvdb. } OPTIONAL { ?s wdt:P580 ?date. }"+
		` SERVICE wikibase:label { bd:serviceParam wikibase:language "en". } } LIMIT 500`)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	var listed []PersonSeries
	for _, row := range rows {
		qid, title := qidOf(row["s"].Value), row["sLabel"].Value
		if title == "" || title == qid {
			continue
		}
		index, seen := at[qid]
		if !seen {
			index = len(listed)
			at[qid] = index
			listed = append(listed, PersonSeries{Title: title})
		}
		series := &listed[index]
		if id, err := strconv.ParseInt(row["tmdb"].Value, 10, 64); err == nil && series.TMDB == 0 {
			series.TMDB = id
		}
		if id, err := strconv.ParseInt(row["tvdb"].Value, 10, 64); err == nil && series.TVDB == 0 {
			series.TVDB = id
		}
		if date := row["date"].Value; len(date) >= 4 {
			if year, err := strconv.Atoi(date[:4]); err == nil && (series.Year == 0 || year < series.Year) {
				series.Year = year
			}
		}
	}
	out := listed[:0]
	for _, series := range listed {
		if series.TMDB > 0 || series.TVDB > 0 {
			out = append(out, series)
		}
	}
	return out, nil
}
