package wikidata

import (
	"context"
	"encoding/json"
)

// musicBrainzArtistProperty is P434, Wikidata's own "MusicBrainz artist ID" claim.
const musicBrainzArtistProperty = "P434"

// MusicBrainzArtists answers the MusicBrainz artist id each QID carries, for the ones that carry one: the link from a
// person known elsewhere (an actor on TMDB) to the same human as a music artist. One request per fifty QIDs.
func (f Fetcher) MusicBrainzArtists(ctx context.Context, qids []string) (map[string]string, error) {
	entities, err := f.entities(ctx, qids, "claims")
	if err != nil {
		return nil, err
	}
	answers := make(map[string]string, len(entities))
	for qid, found := range entities {
		if id := stringClaim(found.Claims, musicBrainzArtistProperty); id != "" {
			answers[qid] = id
		}
	}
	return answers, nil
}

// stringClaim is the value of a string-valued property: the first Wikidata prefers, else the first it does not deprecate.
func stringClaim(claims map[string]json.RawMessage, property string) string {
	var values []struct {
		Rank     string `json:"rank"`
		Mainsnak struct {
			Datavalue struct {
				Value string `json:"value"`
			} `json:"datavalue"`
		} `json:"mainsnak"`
	}
	if raw, found := claims[property]; !found || json.Unmarshal(raw, &values) != nil {
		return ""
	}
	best := ""
	for _, one := range values {
		value := one.Mainsnak.Datavalue.Value
		if value == "" || one.Rank == "deprecated" {
			continue
		}
		if one.Rank == "preferred" {
			return value
		}
		if best == "" {
			best = value
		}
	}
	return best
}
