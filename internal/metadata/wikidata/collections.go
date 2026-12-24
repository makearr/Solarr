package wikidata

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// mbidPattern is a MusicBrainz id; anything else never reaches a query.
var mbidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// collectionsPerQuery bounds one query's VALUES; the ids are indexed, so a larger batch costs the service little.
const collectionsPerQuery = 100

// AlbumFranchise is a franchise or series Wikidata puts an album in; Soundtrack when it is the franchise of the film or
// series the album is the soundtrack of (P406), not one named on the album itself.
type AlbumFranchise struct {
	Franchise
	Soundtrack bool
}

// AlbumFranchises answers, by MusicBrainz release group id (P436), the franchises and series each album is part of and
// those of the work it is the soundtrack of; an album Wikidata does not know is absent.
func (f Fetcher) AlbumFranchises(ctx context.Context, releaseGroups []string) (map[string][]AlbumFranchise, error) {
	out := map[string][]AlbumFranchise{}
	for _, batch := range quotedBatches(releaseGroups, mbidPattern) {
		rows, err := f.sparql(ctx, `SELECT ?id ?f ?fLabel ?parent ?film WHERE {
  VALUES ?id { `+batch+` } ?a wdt:P436 ?id .
  { ?a wdt:P179|wdt:P8345 ?f } UNION { ?film wdt:P406 ?a . ?film wdt:P179|wdt:P8345 ?f }
  OPTIONAL { ?f wdt:P361 ?parent }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "en". } }`)
		if err != nil {
			return out, err
		}
		named, soundtracks := map[string][]Franchise{}, map[string]bool{}
		for _, row := range rows {
			id := row["id"].Value
			franchises, index := addFranchise(named[id], row)
			if index < 0 {
				continue
			}
			named[id] = franchises
			if row["film"].Value != "" {
				soundtracks[id+"/"+franchises[index].QID] = true
			}
		}
		for id, franchises := range named {
			for _, franchise := range franchises {
				out[id] = append(out[id], AlbumFranchise{Franchise: franchise, Soundtrack: soundtracks[id+"/"+franchise.QID]})
			}
		}
	}
	return out, nil
}

// ReleaseGroupItems answers the Wikidata item of each MusicBrainz release group (P436).
func (f Fetcher) ReleaseGroupItems(ctx context.Context, releaseGroups []string) (map[string]string, error) {
	return f.itemsByMBID(ctx, "P436", releaseGroups)
}

// MusicSeriesItems answers the Wikidata item of each MusicBrainz series (P1407).
func (f Fetcher) MusicSeriesItems(ctx context.Context, seriesMBIDs []string) (map[string]string, error) {
	return f.itemsByMBID(ctx, "P1407", seriesMBIDs)
}

// itemsByMBID answers the item each MusicBrainz id names through property; an id Wikidata does not know is absent, and
// one several items claim keeps the lowest.
func (f Fetcher) itemsByMBID(ctx context.Context, property string, mbids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, batch := range quotedBatches(mbids, mbidPattern) {
		rows, err := f.sparql(ctx, `SELECT ?id ?item WHERE { VALUES ?id { `+batch+` } ?item wdt:`+property+` ?id . }`)
		if err != nil {
			return out, err
		}
		for _, row := range rows {
			id, qid := row["id"].Value, qidOf(row["item"].Value)
			if qidPattern.MatchString(qid) && (out[id] == "" || qid < out[id]) {
				out[id] = qid
			}
		}
	}
	return out, nil
}

// ItemFranchises answers, by item, the franchises and series it is part of (P179, P8345, P361) and the ones those are
// part of, sorted; an item with none is absent.
func (f Fetcher) ItemFranchises(ctx context.Context, qids []string) (map[string][]string, error) {
	out := map[string][]string{}
	var valid []string
	for _, qid := range qids {
		if qidPattern.MatchString(qid) && !slices.Contains(valid, qid) {
			valid = append(valid, qid)
		}
	}
	for start := 0; start < len(valid); start += collectionsPerQuery {
		batch := valid[start:min(start+collectionsPerQuery, len(valid))]
		values := make([]string, len(batch))
		for index, qid := range batch {
			values[index] = "wd:" + qid
		}
		rows, err := f.sparql(ctx, `SELECT ?s ?f ?parent WHERE {
  VALUES ?s { `+strings.Join(values, " ")+` } ?s wdt:P179|wdt:P8345|wdt:P361 ?f .
  OPTIONAL { ?f wdt:P361 ?parent } }`)
		if err != nil {
			return out, err
		}
		for _, row := range rows {
			item := qidOf(row["s"].Value)
			for _, found := range []string{qidOf(row["f"].Value), qidOf(row["parent"].Value)} {
				if qidPattern.MatchString(found) && found != item && !slices.Contains(out[item], found) {
					out[item] = append(out[item], found)
				}
			}
		}
	}
	for item := range out {
		slices.Sort(out[item])
	}
	return out, nil
}

// quotedBatches are the valid ids, once each, as the quoted VALUES of one query per batch.
func quotedBatches(ids []string, valid *regexp.Regexp) []string {
	var kept []string
	seen := map[string]bool{}
	for _, id := range ids {
		if valid.MatchString(id) && !seen[id] {
			seen[id] = true
			kept = append(kept, strconv.Quote(id))
		}
	}
	var batches []string
	for start := 0; start < len(kept); start += collectionsPerQuery {
		batches = append(batches, strings.Join(kept[start:min(start+collectionsPerQuery, len(kept))], " "))
	}
	return batches
}
