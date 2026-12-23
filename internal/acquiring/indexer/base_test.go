package indexer_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
)

func TestText_SpellsStructuredParametersForAWordsOnlyIndexer(t *testing.T) {
	cases := []struct {
		request indexer.SearchRequest
		want    string
	}{
		{indexer.SearchRequest{Query: "words", Extra: map[string]string{"artist": "x"}}, "words"},
		{indexer.SearchRequest{Extra: map[string]string{"artist": "Heka", "album": "Zanuvode", "year": "1988"}}, "Heka Zanuvode 1988"},
		{indexer.SearchRequest{Extra: map[string]string{"q": "Show", "season": "1", "ep": "2"}}, "Show S01E02"},
		{indexer.SearchRequest{Extra: map[string]string{"q": "Show", "season": "3"}}, "Show S03"},
	}
	for _, test := range cases {
		if got := indexer.Text(test.request); got != test.want {
			t.Errorf("Text(%+v) = %q, want %q", test.request, got, test.want)
		}
	}
}

func TestKeep_DropsOtherTopCategoriesAndKeepsAllThatWasAnswered(t *testing.T) {
	items := []indexer.RawItem{{Title: "a", Categories: []int{3040}}, {Title: "b", Categories: []int{5000}}, {Title: "c"}, {Title: "d", Categories: []int{3010}}}
	got := indexer.Keep(indexer.SearchRequest{Categories: []int{3000}, Limit: 2}, items)
	var titles []string
	for _, item := range got {
		titles = append(titles, item.Title)
	}
	if !reflect.DeepEqual(titles, []string{"a", "c", "d"}) {
		t.Errorf("kept = %v", titles)
	}
}

func TestProtocolOf_KnowsEveryImplementation(t *testing.T) {
	for impl, want := range map[string]string{
		indexer.ImplNewznab: "usenet", indexer.ImplTorznab: "torrent", indexer.ImplRedacted: "torrent", indexer.ImplSoulseek: "ddl",
		indexer.ImplThePirateBay: "torrent",
	} {
		if got := indexer.ProtocolOf(impl); got != want {
			t.Errorf("ProtocolOf(%s) = %s, want %s", impl, got, want)
		}
	}
}

func TestFlexInt_ReadsNumbersAndStrings(t *testing.T) {
	var parsed struct{ A, B, C indexer.FlexInt }
	if err := json.Unmarshal([]byte(`{"A":12,"B":"34","C":""}`), &parsed); err != nil || parsed.A != 12 || parsed.B != 34 || parsed.C != 0 {
		t.Errorf("parsed = %+v, %v", parsed, err)
	}
}

func TestMagnet_CarriesTheHashAndTrackers(t *testing.T) {
	link := indexer.Magnet("ABCDEF", "Album", []string{"udp://b:1", "udp://a:1"})
	if !strings.HasPrefix(link, "magnet:?") || !strings.Contains(link, "xt=urn%3Abtih%3Aabcdef") || !strings.Contains(link, "&tr=udp%3A%2F%2Fa%3A1&tr=udp%3A%2F%2Fb%3A1") {
		t.Errorf("magnet = %s", link)
	}
}

// Every catalog preset is unique and has an address, except the generic entries.
func TestNewznabDefinitions_AreUniqueAndAddressed(t *testing.T) {
	seen := map[string]bool{}
	for _, definition := range indexer.NewznabDefinitions() {
		if seen[definition.ID] {
			t.Errorf("%s twice", definition.ID)
		}
		seen[definition.ID] = true
		generic := definition.ID == "newznab" || definition.ID == "torznab"
		if generic == (len(definition.BaseURLs) > 0) {
			t.Errorf("%s: base URLs %v", definition.ID, definition.BaseURLs)
		}
	}
	if len(seen) < 20 {
		t.Errorf("only %d presets", len(seen))
	}
}

func TestLimitReached(t *testing.T) {
	for body, want := range map[string]bool{
		`<?xml version="1.0"?><error code="500" description="Request limit reached"/>`:     true,
		`<error code="501" description="Download limit reached"/>`:                         true,
		`<error code="100" description="Incorrect user credentials"/>`:                     false,
		`<rss><channel><item/></channel></rss>`:                                            false,
		`{"id":"1","result":null,"error":{"code":-32002,"message":"Call Limit Exceeded"}}`: true,
		`{"status":"failure","error":"Rate limit exceeded"}`:                               true,
		`{"status":"failure","error":"Invalid API key"}`:                                   false,
		`{"id":"1","result":{"torrents":[{"name":"Call Limit Exceeded"}]},"error":null}`:   false,
		`{"status":"failure","error":"Too many requests"}`:                                 true,
		`{"result":{"torrents":[]},"note":{"error":{"message":"call limit exceeded"}}}`:    false,
	} {
		if got := indexer.LimitReached([]byte(body)); got != want {
			t.Errorf("LimitReached(%q) = %v, want %v", body, got, want)
		}
	}
}

func TestAccountRefused(t *testing.T) {
	for body, want := range map[string]bool{
		`<error code="100" description="Incorrect user credentials"/>`: true,
		`<error code="101" description="Account suspended"/>`:          true,
		`<error code="102" description="Insufficient privileges"/>`:    true,
		`<error code="910" description="API disabled"/>`:               true,
		`<error code="500" description="Request limit reached"/>`:      false,
		`<error code="300" description="No such item"/>`:               false,
		`<rss><channel><item/></channel></rss>`:                        false,
	} {
		if got := indexer.AccountRefused([]byte(body)); got != want {
			t.Errorf("AccountRefused(%q) = %v, want %v", body, got, want)
		}
	}
}

// IDX-6: a special is asked for by number, a season alone by its pack name, a daily episode by its date.
func TestText_SpellsSpecialsSeasonsAndDailyEpisodes(t *testing.T) {
	for name, tc := range map[string]struct {
		extra map[string]string
		want  string
	}{
		"special":        {map[string]string{"q": "Show", "season": "0", "ep": "5"}, "Show S00E05"},
		"episode":        {map[string]string{"q": "Show", "season": "2", "ep": "3"}, "Show S02E03"},
		"season pack":    {map[string]string{"q": "Show", "season": "2"}, "Show S02"},
		"all specials":   {map[string]string{"q": "Show", "season": "0"}, "Show S00"},
		"episode zero":   {map[string]string{"q": "Show", "season": "2", "ep": "0"}, "Show S02"},
		"daily":          {map[string]string{"q": "Show", "season": "2024", "ep": "05/01"}, "Show 2024 05 01"},
		"no numbering":   {map[string]string{"q": "Show"}, "Show"},
		"episode no key": {map[string]string{"q": "Show", "ep": "3"}, "Show"},
	} {
		if got := indexer.Text(indexer.SearchRequest{Extra: tc.extra}); got != tc.want {
			t.Errorf("%s: Text = %q, want %q", name, got, tc.want)
		}
	}
}

// The trackers whose rules limit an API key declare it; others state none (IDX-7 step 3).
func TestDefaultQueriesPerHour(t *testing.T) {
	got := map[string]int64{}
	for _, impl := range []string{indexer.ImplBroadcastheNet, indexer.ImplRedacted, indexer.ImplOrpheus, indexer.ImplNewznab, indexer.ImplHDBits} {
		got[impl] = indexer.DefaultQueriesPerHour(impl)
	}
	want := map[string]int64{indexer.ImplBroadcastheNet: 150, indexer.ImplRedacted: 3600, indexer.ImplOrpheus: 3600, indexer.ImplNewznab: 0, indexer.ImplHDBits: 0}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("allowances = %v, want %v", got, want)
	}
}
