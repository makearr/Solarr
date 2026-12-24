package wikidata

import (
	"context"
	"strconv"
	"strings"
)

// FilmFranchises answers the franchises Wikidata puts each film in ("part of the series", "media franchise"), by the
// film's TMDB id, a batch of films per query; a film it does not know is absent. A franchise carries the franchises it
// is part of, so a phase can be joined to its cinematic universe.
func (f Fetcher) FilmFranchises(ctx context.Context, tmdbIDs []int64) (map[int64][]Franchise, error) {
	out := map[int64][]Franchise{}
	for start := 0; start < len(tmdbIDs); start += tiesPerQuery {
		batch := tmdbIDs[start:min(start+tiesPerQuery, len(tmdbIDs))]
		values := make([]string, len(batch))
		for index, id := range batch {
			values[index] = strconv.Quote(strconv.FormatInt(id, 10))
		}
		rows, err := f.sparql(ctx, `SELECT ?id ?f ?fLabel ?parent WHERE {
  VALUES ?id { `+strings.Join(values, " ")+` } ?s wdt:P4947 ?id .
  { ?s wdt:P179 ?f } UNION { ?s wdt:P8345 ?f }
  OPTIONAL { ?f wdt:P361 ?parent }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "en". } }`)
		if err != nil {
			return out, err
		}
		for _, row := range rows {
			id, err := strconv.ParseInt(row["id"].Value, 10, 64)
			if err != nil {
				continue
			}
			if franchises, index := addFranchise(out[id], row); index >= 0 {
				out[id] = franchises
			}
		}
	}
	return out, nil
}
