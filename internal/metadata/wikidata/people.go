package wikidata

import "context"

// ArtistItem is the Wikidata item of a music artist and the TMDB person it says the artist is.
type ArtistItem struct{ QID, TMDBPerson string }

// ArtistPeople answers, by MusicBrainz artist id (P434), the item and TMDB person id (P4985) of each artist that has
// both; one with several items keeps the lowest.
func (f Fetcher) ArtistPeople(ctx context.Context, artistIDs []string) (map[string]ArtistItem, error) {
	out := map[string]ArtistItem{}
	for _, batch := range quotedBatches(artistIDs, mbidPattern) {
		rows, err := f.sparql(ctx, `SELECT ?id ?a ?tmdb WHERE { VALUES ?id { `+batch+` } ?a wdt:P434 ?id ; wdt:P4985 ?tmdb . }`)
		if err != nil {
			return out, err
		}
		for _, row := range rows {
			qid := qidOf(row["a"].Value)
			if have, found := out[row["id"].Value]; qidPattern.MatchString(qid) && (!found || qid < have.QID) {
				out[row["id"].Value] = ArtistItem{QID: qid, TMDBPerson: row["tmdb"].Value}
			}
		}
	}
	return out, nil
}
