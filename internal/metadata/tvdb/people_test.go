package tvdb_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/tvdb"
)

// Shapes of /search/remoteid, /search?type=people and /people/{id}/extended as read live 2026-12-11; names invented.
const personAnswer = `{"data":{"id":501,"name":"Example Actor","remoteIds":[{"id":"nm0000001","type":16,"sourceName":"IMDB"},{"id":"77","type":15,"sourceName":"TheMovieDB.com"}],
	"characters":[
	{"seriesId":null,"series":null,"movie":{"name":"A Film","year":"1999"},"peopleType":"Actor"},
	{"seriesId":10,"series":{"name":"Example Show","year":"2008"},"peopleType":"Actor"},
	{"seriesId":11,"series":{"name":"Other Show","year":"1996"},"peopleType":"Guest Star"},
	{"seriesId":11,"series":{"name":"Other Show","year":"1996"},"peopleType":"Guest Star"},
	{"seriesId":11,"series":{"name":"Other Show","year":"1996"},"peopleType":"Director"}]}}`

var wantCredits = []tvdb.PersonCredit{
	{SeriesID: 10, Title: "Example Show", Year: 2008, Role: "Actor", Entries: 1},
	{SeriesID: 11, Title: "Other Show", Year: 1996, Role: "Guest Star", Entries: 2},
	{SeriesID: 11, Title: "Other Show", Year: 1996, Role: "Director", Entries: 1},
}

func TestPersonCreditsFoundByImdbIDGroupSeriesRoles(t *testing.T) {
	transport := &routed{answers: map[string]string{
		"/v4/login":                     loginAnswer,
		"/v4/search/remoteid/nm0000001": `{"data":[{"people":{"id":501,"name":"Example Actor"}}]}`,
		"/v4/people/501/extended":       personAnswer,
	}}
	got, err := newClient(t, transport, "k").PersonCredits(t.Context(), tvdb.PersonRef{IMDb: "nm0000001", TMDB: 77, Name: "Example Actor"})
	if err != nil || !reflect.DeepEqual(got, wantCredits) {
		t.Errorf("credits = %+v, err = %v", got, err)
	}
}

func TestPersonCreditsByNameNeedTheSameTMDBID(t *testing.T) {
	transport := &routed{answers: map[string]string{
		"/v4/login": loginAnswer,
		"/v4/search?query=Example+Actor&type=people": `{"data":[{"tvdb_id":"900","name":"Example Actor","aliases":[]},{"tvdb_id":"501","name":"example actor"}]}`,
		"/v4/people/900/extended":                    `{"data":{"id":900,"remoteIds":[{"id":"1","type":15,"sourceName":"TheMovieDB.com"}],"characters":[]}}`,
		"/v4/people/501/extended":                    personAnswer,
	}}
	got, err := newClient(t, transport, "k").PersonCredits(t.Context(), tvdb.PersonRef{TMDB: 77, Name: "Example Actor"})
	if err != nil || !reflect.DeepEqual(got, wantCredits) {
		t.Errorf("credits = %+v, err = %v", got, err)
	}
	other := &routed{answers: transport.answers}
	got, err = newClient(t, other, "k").PersonCredits(t.Context(), tvdb.PersonRef{TMDB: 78, Name: "Example Actor"})
	if err != nil || got != nil {
		t.Errorf("a namesake with another TMDB id gave %+v, err = %v", got, err)
	}
}

func TestPersonCreditsWithoutAnIDOrAnUnknownPersonAreNil(t *testing.T) {
	transport := &routed{answers: map[string]string{"/v4/login": loginAnswer}}
	got, err := newClient(t, transport, "k").PersonCredits(t.Context(), tvdb.PersonRef{Name: "Example Actor"})
	if err != nil || got != nil || len(transport.seen) != 0 {
		t.Errorf("credits = %+v, err = %v, requests = %v", got, err, transport.seen)
	}
}
