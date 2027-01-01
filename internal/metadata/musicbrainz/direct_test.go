package musicbrainz_test

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

const (
	okComputerRG      = "f942644a-ab65-421d-88dd-560e55701a8d"
	okComputerRelease = "de0b6752-1be7-4325-820f-499d6c3b22ec"
)

// Payloads trimmed from real musicbrainz.org responses (fetched live against these
// MBIDs while designing this package), not invented -- the point is catching a
// field-name regression against the real API shape, kebab-case included.
const directReleaseGroupBody = `{
  "id": "f942644a-ab65-421d-88dd-560e55701a8d",
  "title": "KI Pecezinu",
  "primary-type": "Album",
  "first-release-date": "1997-05-21",
  "rating": {"value": 4.2, "votes-count": 12},
  "tags": [{"name": "lo-fi", "count": 3}],
  "aliases": [{"name": "Pecezinu"}, {"name": ""}],
  "artist-credit": [
    {
      "name": "Katupoken",
      "joinphrase": "",
      "artist": {
        "id": "6a919df6-4454-4717-87a1-176902fcc065",
        "name": "Katupoken",
        "sort-name": "Katupoken",
        "type": "Group",
        "country": "GB"
      }
    }
  ],
  "genres": [
    {"name": "alternative rock", "count": 25},
    {"name": "art rock", "count": 13}
  ],
  "relations": [
    {"type": "discogs", "url": {"resource": "https://www.discogs.com/master/25438"}},
    {"type": "wikidata", "url": {"resource": "https://www.wikidata.org/wiki/Q202996"}}
  ]
}`

const directReleaseBody = `{
  "id": "de0b6752-1be7-4325-820f-499d6c3b22ec",
  "title": "KI Pecezinu",
  "date": "1997-06-16",
  "status": "Official",
  "country": "GB",
  "barcode": "5000000000012",
  "disambiguation": "deluxe edition",
  "packaging": "Jewel Case",
  "text-representation": {"language": "eng", "script": "Latn"},
  "label-info": [
    {"label": {"name": "Parlophone"}, "catalog-number": "CAT-0002"}
  ],
  "media": [
    {
      "position": 1,
      "format": "CD",
      "title": "Live in Pecez",
      "tracks": [
        {
          "number": "1", "position": 1, "title": "Sesoge", "length": 284400,
          "artist-credit": [{"name": "Katupoken", "artist": {"id": "6a919df6-4454-4717-87a1-176902fcc065", "name": "Katupoken"}}],
          "recording": {"id": "04f5ec2b-3222-4ab9-82eb-989f27b4287b", "title": "Sesoge", "length": 284386, "isrcs": ["XXA000000001"]}
        },
        {
          "number": "2", "position": 2, "title": "", "length": null,
          "recording": {"id": "6a93f0bd-98a7-4d8e-897e-1749fa9ad320", "title": "Zosidedu Bukerez", "length": 383000}
        }
      ]
    }
  ]
}`

func TestDirect_AlbumParsesTheRealFieldShape(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/" + okComputerRG + "?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels": {
			status: http.StatusOK, body: directReleaseGroupBody,
		},
		"https://musicbrainz.invalid/release/" + okComputerRelease + "?fmt=json&inc=recordings+artist-credits+isrcs+labels+media": {
			status: http.StatusOK, body: directReleaseBody,
		},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := musicbrainz.NewDirect(client, "https://musicbrainz.invalid")

	rg, release, err := source.Album(t.Context(), okComputerRG, okComputerRelease)
	if err != nil {
		t.Fatalf("Album: %v", err)
	}

	if rg.Title != "KI Pecezinu" || rg.PrimaryType != "Album" || rg.FirstReleaseDate != "1997-05-21" {
		t.Errorf("ReleaseGroup = %+v, want the real field shape mapped through", rg)
	}
	if len(rg.ArtistCredit) != 1 || rg.ArtistCredit[0].MBID != "6a919df6-4454-4717-87a1-176902fcc065" ||
		rg.ArtistCredit[0].Name != "Katupoken" || rg.ArtistCredit[0].ArtistName != "Katupoken" {
		t.Errorf("ArtistCredit = %+v, want Katupoken's own id and name", rg.ArtistCredit)
	}
	if len(rg.Genres) != 2 || rg.Genres[0].Name != "alternative rock" || rg.Genres[0].Count != 25 {
		t.Errorf("Genres = %+v, want alternative rock first with its vote count", rg.Genres)
	}
	if !reflect.DeepEqual(rg.Tags, []musicbrainz.Genre{{Name: "lo-fi", Count: 3}}) || !reflect.DeepEqual(rg.Aliases, []string{"Pecezinu"}) {
		t.Errorf("Tags = %+v Aliases = %+v, want the folksonomy tag and the one named alias", rg.Tags, rg.Aliases)
	}
	if rg.Rating != (musicbrainz.Rating{Value: 4.2, Votes: 12}) {
		t.Errorf("Rating = %+v, want 4.2 from 12 votes", rg.Rating)
	}
	if rg.WikidataQID != "Q202996" {
		t.Errorf("WikidataQID = %q, want Q202996 extracted from the wikidata relation, ignoring the discogs one", rg.WikidataQID)
	}
	if release.Status != "official" {
		t.Errorf("Status = %q, want lowercased %q", release.Status, "official")
	}
	if release.LabelName != "Parlophone" || release.CatalogueNumber != "CAT-0002" {
		t.Errorf("label-info not mapped: LabelName=%q CatalogueNumber=%q", release.LabelName, release.CatalogueNumber)
	}
	if release.Barcode != "5000000000012" || release.Country != "GB" {
		t.Errorf("Release = %+v, missing barcode/country", release)
	}
	if len(release.Media) != 1 || len(release.Media[0].Tracks) != 2 {
		t.Fatalf("Media = %+v, want one medium of two tracks", release.Media)
	}

	if release.Disambiguation != "deluxe edition" || release.Packaging != "Jewel Case" ||
		release.Language != "eng" || release.Script != "Latn" || release.Media[0].Title != "Live in Pecez" {
		t.Errorf("edition fields = %+v, want disambiguation, packaging, language, script and medium title", release)
	}

	first := release.Media[0].Tracks[0]
	if len(first.ArtistCredit) != 1 || first.ArtistCredit[0].Name != "Katupoken" || len(first.ISRCs) != 1 || first.ISRCs[0] != "XXA000000001" {
		t.Errorf("track 1 credit/ISRC = %+v %v, want the track credit and its ISRC", first.ArtistCredit, first.ISRCs)
	}
	if first.Title != "Sesoge" || first.DurationMs != 284400 || first.RecordingMBID != "04f5ec2b-3222-4ab9-82eb-989f27b4287b" {
		t.Errorf("track 1 = %+v, want the track's own title and length", first)
	}

	// Track 2 has no title and a null length: both must fall back to the
	// recording, which always has both, rather than surfacing empty/zero.
	second := release.Media[0].Tracks[1]
	if second.Title != "Zosidedu Bukerez" {
		t.Errorf("track 2 title = %q, want the recording's title as fallback", second.Title)
	}
	if second.DurationMs != 383000 {
		t.Errorf("track 2 duration = %d, want the recording's length as fallback", second.DurationMs)
	}
}

// An empty releaseMBID answers the release group alone, without the second
// /release/ call at all -- proxy_test.go's own equivalent explains why this
// matters (section 21.3's manual-resolve action).
func TestDirect_AlbumWithNoReleaseMBIDSkipsTheReleaseCall(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/" + okComputerRG + "?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels": {
			status: http.StatusOK, body: directReleaseGroupBody,
		},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := musicbrainz.NewDirect(client, "https://musicbrainz.invalid")

	rg, release, err := source.Album(t.Context(), okComputerRG, "")
	if err != nil {
		t.Fatalf("Album: %v", err)
	}
	if rg.Title != "KI Pecezinu" {
		t.Errorf("ReleaseGroup = %+v, want the release group's own fields still populated", rg)
	}
	if release.MBID != "" || release.Title != "" || len(release.Media) != 0 {
		t.Errorf("Release = %+v, want a zero value -- no /release/ URL was even stubbed", release)
	}
}

// A release group looked up by id keeps its secondary types: without them XT/QK's 16-disc box
// set "The Collection" ranked as a studio album and took a playlist folder (2026-09-27).
func TestDirect_AlbumKeepsTheReleaseGroupsSecondaryTypes(t *testing.T) {
	body := `{"id":"rg-collection","title":"The Collection","primary-type":"Album","secondary-types":["Compilation"],"first-release-date":"2012-11-19"}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/rg-collection?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels": {status: http.StatusOK, body: body},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")

	rg, _, err := source.Album(t.Context(), "rg-collection", "")
	if err != nil {
		t.Fatalf("Album: %v", err)
	}
	if !slices.Equal(rg.SecondaryTypes, []string{"Compilation"}) {
		t.Errorf("SecondaryTypes = %v, want [Compilation]", rg.SecondaryTypes)
	}
}

func TestDirect_NameIsTheBreakerBucketKey(t *testing.T) {
	source := musicbrainz.NewDirect(newTestClient(t, &fakeTransport{}, musicbrainz.DirectName), "https://musicbrainz.invalid")
	if source.Name() != musicbrainz.DirectName {
		t.Errorf("Name() = %q, want %q", source.Name(), musicbrainz.DirectName)
	}
}

// BrainzMash is a ws/2 mirror pool: the same requests against its own base URL, under its own bucket.
func TestBrainzMash_AlbumAsksItsOwnBaseURLUnderItsOwnBucket(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://brainzmash.invalid/ws/2/release-group/" + okComputerRG + "?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels": {
			status: http.StatusOK, body: directReleaseGroupBody,
		},
	}}
	source := musicbrainz.NewBrainzMash(newTestClient(t, transport, musicbrainz.BrainzMashName), "https://brainzmash.invalid/ws/2")

	if source.Name() != musicbrainz.BrainzMashName {
		t.Errorf("Name() = %q, want %q", source.Name(), musicbrainz.BrainzMashName)
	}
	rg, _, err := source.Album(t.Context(), okComputerRG, "")
	if err != nil {
		t.Fatalf("Album: %v", err)
	}
	if rg.Title != "KI Pecezinu" || rg.WikidataQID != "Q202996" {
		t.Errorf("ReleaseGroup = %+v, want KI Pecezinu parsed from the pool's ws/2 answer", rg)
	}
}

// directSearchBody is trimmed from a real live musicbrainz.org search response
// (fetched while designing this method), same discipline as the payloads above --
// two release groups, the second carrying a two-artist credit to prove the join.
const directSearchBody = `{
  "created": "2026-09-03T21:13:36.169Z",
  "count": 2,
  "release-groups": [
    {
      "id": "502fde2b-12b2-47e7-8d88-c88dda56f8ad",
      "title": "The Sezo Siluko",
      "primary-type": "Album",
      "first-release-date": "1978-01-12",
      "artist-credit": [{"name": "Vutu Doci"}]
    },
    {
      "id": "11111111-2222-3333-4444-555555555555",
      "title": "Duet Album",
      "primary-type": "Album",
      "first-release-date": "2001-01-01",
      "artist-credit": [{"name": "Artist One", "artist": {"name": "One"}}, {"name": "Artist Two", "artist": {"name": "Two"}}]
    }
  ]
}`

func TestDirect_SearchReleaseGroupsParsesTheRealFieldShape(t *testing.T) {
	query := `(artist:"Vutu Doci" OR artistname:"Vutu Doci") AND releasegroup:"The Sezo Siluko"`
	requestURL := "https://musicbrainz.invalid/release-group/?query=" + url.QueryEscape(query) + "&fmt=json&limit=5"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		requestURL: {status: http.StatusOK, body: directSearchBody},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := searcherFor(t, musicbrainz.NewDirect(client, "https://musicbrainz.invalid"))

	matches, err := source.SearchReleaseGroups(t.Context(), "Vutu Doci", "The Sezo Siluko", 5)
	if err != nil {
		t.Fatalf("SearchReleaseGroups: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("matches = %+v, want 2", matches)
	}
	if matches[0].MBID != "502fde2b-12b2-47e7-8d88-c88dda56f8ad" || matches[0].Title != "The Sezo Siluko" ||
		matches[0].ArtistCredit != "Vutu Doci" || matches[0].FirstReleaseDate != "1978-01-12" {
		t.Errorf("matches[0] = %+v, want the real field shape mapped through", matches[0])
	}
	if matches[1].ArtistCredit != "Artist One & Artist Two" || matches[1].ArtistNames != "One & Two" {
		t.Errorf("ArtistCredit = %q, ArtistNames = %q; want both joined", matches[1].ArtistCredit, matches[1].ArtistNames)
	}
}

func TestDirect_SearchReleaseGroupsEscapesLuceneSpecialCharacters(t *testing.T) {
	query := `(artist:"Guns \"N\" Roses" OR artistname:"Guns \"N\" Roses") AND releasegroup:"Fak Your Begogiro"`
	requestURL := "https://musicbrainz.invalid/release-group/?query=" + url.QueryEscape(query) + "&fmt=json&limit=5"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		requestURL: {status: http.StatusOK, body: `{"release-groups":[]}`},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := searcherFor(t, musicbrainz.NewDirect(client, "https://musicbrainz.invalid"))

	if _, err := source.SearchReleaseGroups(t.Context(), `Guns "N" Roses`, "Fak Your Begogiro", 5); err != nil {
		t.Fatalf("SearchReleaseGroups: %v, want the quote escaped rather than breaking the query", err)
	}
}

// What a person types is words, never a query: "AC/DC" would open a regular expression, "Night: One" name a field.
func TestDirect_AFreeTextSearchTakesEveryCharacterAsItIs(t *testing.T) {
	escaped := url.QueryEscape(`Fak\/Your\: Begogiro\?`)
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/?query=" + escaped + "&fmt=json&limit=5": {status: http.StatusOK, body: `{"release-groups":[]}`},
		"https://musicbrainz.invalid/artist/?query=" + escaped + "&fmt=json&limit=5":        {status: http.StatusOK, body: `{"artists":[]}`},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")
	if _, err := querySearcherFor(t, source).SearchReleaseGroupsByQuery(t.Context(), "Fak/Your: Begogiro?", 5); err != nil {
		t.Errorf("albums: %v", err)
	}
	artists, ok := source.(musicbrainz.ArtistSearcher)
	if !ok {
		t.Fatalf("%T does not search artists", source)
	}
	if _, err := artists.SearchArtists(t.Context(), "Fak/Your: Begogiro?", 5); err != nil {
		t.Errorf("artists: %v", err)
	}
}

// searcherFor asserts a Source also implements Searcher -- direct.go's own
// capability, not part of the Source interface itself.
func searcherFor(t *testing.T, source musicbrainz.Source) musicbrainz.Searcher {
	t.Helper()
	searcher, ok := source.(musicbrainz.Searcher)
	if !ok {
		t.Fatalf("%T does not implement Searcher", source)
	}
	return searcher
}

// querySearcherFor asserts a Source also implements QuerySearcher.
func querySearcherFor(t *testing.T, source musicbrainz.Source) musicbrainz.QuerySearcher {
	t.Helper()
	searcher, ok := source.(musicbrainz.QuerySearcher)
	if !ok {
		t.Fatalf("%T does not implement QuerySearcher", source)
	}
	return searcher
}

// The free-text search (todo 4.17) sends the raw query unscoped -- no
// artist:/releasegroup: fields to split it into -- and parses the exact same
// response shape SearchReleaseGroups already does.
func TestDirect_SearchReleaseGroupsByQueryParsesTheRealFieldShape(t *testing.T) {
	query := "Vutu Doci Rook Inside"
	requestURL := "https://musicbrainz.invalid/release-group/?query=" + url.QueryEscape(query) + "&fmt=json&limit=5"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		requestURL: {status: http.StatusOK, body: directSearchBody},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := querySearcherFor(t, musicbrainz.NewDirect(client, "https://musicbrainz.invalid"))

	matches, err := source.SearchReleaseGroupsByQuery(t.Context(), query, 5)
	if err != nil {
		t.Fatalf("SearchReleaseGroupsByQuery: %v", err)
	}
	if len(matches) != 2 || matches[0].MBID != "502fde2b-12b2-47e7-8d88-c88dda56f8ad" {
		t.Errorf("matches = %+v, want the same two release groups the fielded search parses", matches)
	}
}

const soloArtistMBID = "7349bf30-0f8b-4d17-80a0-ec5991d29d31"

// Trimmed from a real live response (fetched while designing this method),
// same discipline as the payloads above.
const directArtistBody = `{
  "id": "7349bf30-0f8b-4d17-80a0-ec5991d29d31",
  "name": "Vutu Doci",
  "aliases": [{"name": "Vudu Doci", "type": "Artist name"}, {"name": "V. Doci"}],
  "sort-name": "Doci, Vutu",
  "disambiguation": "",
  "type": "Person",
  "gender": "Female",
  "country": "GB",
  "area": {"name": "England"},
  "begin-area": {"name": "Welling"},
  "life-span": {"begin": "1950-01-02", "end": null, "ended": false},
  "relations": [
    {"type": "official homepage", "url": {"resource": "https://xajuxoks.com"}},
    {"type": "wikidata", "url": {"resource": "https://www.wikidata.org/wiki/Q7001"}}
  ]
}`

func TestDirect_ArtistParsesTheRealFieldShapeAndFindsTheWikidataQID(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/artist/" + soloArtistMBID + "?fmt=json&inc=url-rels+aliases+genres": {
			status: http.StatusOK, body: directArtistBody,
		},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := artistLookupFor(t, musicbrainz.NewDirect(client, "https://musicbrainz.invalid"))

	artist, err := source.Artist(t.Context(), soloArtistMBID)
	if err != nil {
		t.Fatalf("Artist: %v", err)
	}

	if artist.Name != "Vutu Doci" || artist.SortName != "Doci, Vutu" || artist.Type != "Person" {
		t.Errorf("Artist = %+v, want the real field shape mapped through", artist)
	}
	if artist.Gender != "Female" || artist.Country != "GB" {
		t.Errorf("Artist = %+v, missing gender/country", artist)
	}
	if artist.Area != "England" || artist.BeginArea != "Welling" {
		t.Errorf("Artist = %+v, want area/begin-area names", artist)
	}
	if artist.Born != "1950-01-02" || artist.Died != "" {
		t.Errorf("Artist = %+v, want life-span begin mapped to Born, no Died", artist)
	}
	if len(artist.Aliases) != 2 || artist.Aliases[0] != "Vudu Doci" || artist.Aliases[1] != "V. Doci" {
		t.Errorf("Aliases = %v, want both names from inc=aliases", artist.Aliases)
	}
	if artist.WikidataQID != "Q7001" {
		t.Errorf("WikidataQID = %q, want Q7001 extracted from the wikidata relation, ignoring the homepage one", artist.WikidataQID)
	}
}

// artistLookupFor asserts a Source also implements ArtistLookup.
func artistLookupFor(t *testing.T, source musicbrainz.Source) musicbrainz.ArtistLookup {
	t.Helper()
	lookup, ok := source.(musicbrainz.ArtistLookup)
	if !ok {
		t.Fatalf("%T does not implement ArtistLookup", source)
	}
	return lookup
}

func TestDirect_AlbumFailsWhenTheReleaseGroupCallFails(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := musicbrainz.NewDirect(client, "https://musicbrainz.invalid")

	if _, _, err := source.Album(t.Context(), okComputerRG, okComputerRelease); err == nil {
		t.Fatal("Album succeeded with no response configured for either call")
	}
}

const radioheadMBID = "6a919df6-4454-4717-87a1-176902fcc065"

// Trimmed from a real live response (fetched while designing this method,
// `curl "https://musicbrainz.org/ws/2/release-group?artist=<mbid>...&fmt=json"`),
// same discipline as the payloads above -- secondary-types included, since
// subscription.expand's default filters (compilation/live/remix/dj-mix/
// mixtape) are the whole reason this method exists.
const directBrowseBody = `{
  "release-group-count": 585,
  "release-group-offset": 0,
  "release-groups": [
    {"id": "f942644a-ab65-421d-88dd-560e55701a8d", "title": "KI Pecezinu",
     "primary-type": "Album", "first-release-date": "1997-05-21", "secondary-types": []},
    {"id": "374e7653-f620-4dc4-8e81-a90cd1f396ea", "title": "Live in Fefobo (September 2016)",
     "primary-type": "Album", "first-release-date": "2016-09-25", "secondary-types": ["Live"]},
    {"id": "ee3e942f-4433-400c-8f8d-38a7fcadc655", "title": "Greenhouse Effect vs. Katupoken",
     "primary-type": "Album", "first-release-date": "2004-01-01", "secondary-types": ["Remix"]}
  ]
}`

func TestDirect_ArtistReleaseGroupsParsesTheRealFieldShapeIncludingSecondaryTypes(t *testing.T) {
	requestURL := "https://musicbrainz.invalid/release-group?artist=" + radioheadMBID + "&release-group-status=website-default&limit=100&offset=0&fmt=json"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		requestURL: {status: http.StatusOK, body: directBrowseBody},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := discographyFor(t, musicbrainz.NewDirect(client, "https://musicbrainz.invalid"))

	groups, err := source.ArtistReleaseGroups(t.Context(), radioheadMBID)
	if err != nil {
		t.Fatalf("ArtistReleaseGroups: %v", err)
	}
	if len(groups) != 3 {
		t.Fatalf("groups = %+v, want 3", groups)
	}
	if groups[0].Title != "KI Pecezinu" || len(groups[0].SecondaryTypes) != 0 {
		t.Errorf("groups[0] = %+v, want KI Pecezinu with no secondary types", groups[0])
	}
	if groups[1].SecondaryTypes == nil || groups[1].SecondaryTypes[0] != "Live" {
		t.Errorf("groups[1].SecondaryTypes = %v, want [Live]", groups[1].SecondaryTypes)
	}
	if groups[2].SecondaryTypes == nil || groups[2].SecondaryTypes[0] != "Remix" {
		t.Errorf("groups[2].SecondaryTypes = %v, want [Remix]", groups[2].SecondaryTypes)
	}
	if len(transport.requested) != 1 {
		t.Errorf("requested = %v, want paging to stop after one short page", transport.requested)
	}
}

func TestDirect_ArtistReleaseGroupsPagesUntilAShortPage(t *testing.T) {
	fullPage := make([]byte, 0, 8192)
	fullPage = append(fullPage, `{"release-group-count": 150, "release-groups": [`...)
	for i := range 100 {
		if i > 0 {
			fullPage = append(fullPage, ',')
		}
		fullPage = append(fullPage,
			[]byte(`{"id": "00000000-0000-0000-0000-00000000`+twoDigits(i)+`", "title": "Page One"}`)...)
	}
	fullPage = append(fullPage, `]}`...)

	page0 := "https://musicbrainz.invalid/release-group?artist=" + radioheadMBID + "&release-group-status=website-default&limit=100&offset=0&fmt=json"
	page1 := "https://musicbrainz.invalid/release-group?artist=" + radioheadMBID + "&release-group-status=website-default&limit=100&offset=100&fmt=json"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		page0: {status: http.StatusOK, body: string(fullPage)},
		page1: {status: http.StatusOK, body: `{"release-group-count": 150, "release-groups": [` +
			`{"id": "11111111-1111-1111-1111-111111111111", "title": "Page Two"}]}`},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := discographyFor(t, musicbrainz.NewDirect(client, "https://musicbrainz.invalid"))

	groups, err := source.ArtistReleaseGroups(t.Context(), radioheadMBID)
	if err != nil {
		t.Fatalf("ArtistReleaseGroups: %v", err)
	}
	if len(groups) != 101 {
		t.Fatalf("groups = %d, want 101 across two pages", len(groups))
	}
	if len(transport.requested) != 2 {
		t.Errorf("requested %d pages, want exactly 2", len(transport.requested))
	}
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// discographyFor asserts a Source also implements Discography.
func discographyFor(t *testing.T, source musicbrainz.Source) musicbrainz.Discography {
	t.Helper()
	discography, ok := source.(musicbrainz.Discography)
	if !ok {
		t.Fatalf("%T does not implement Discography", source)
	}
	return discography
}

// One browse request lists every release of the group with its tracklist.
func TestDirect_ReleasesBrowsesTheGroupsReleasesWithTracks(t *testing.T) {
	const body = `{"release-count": 2, "releases": [
	  {"id": "rel-standard", "title": "Detisisu Binip", "status": "Official", "date": "1991-11-04",
	   "media": [{"position": 1, "format": "CD", "tracks": [
	     {"position": 1, "number": "1", "title": "Detisisu Binip", "recording": {"id": "rec-1"}},
	     {"position": 2, "number": "2", "title": "Covabapoz Fofu", "recording": {"id": "rec-2"}}]}]},
	  {"id": "rel-promo", "title": "Detisisu Binip", "status": "Promotion", "date": "1991",
	   "media": [{"position": 1, "format": "CD", "tracks": [
	     {"position": 1, "number": "1", "title": "Covabapoz Fofu", "recording": {"id": "rec-2"}}]}]}]}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://mb.invalid/release?release-group=rg-shepherd&fmt=json&inc=recordings+artist-credits+isrcs+labels+media&limit=100&offset=0": {
			status: http.StatusOK, body: body,
		},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://mb.invalid")
	lister, ok := source.(musicbrainz.ReleaseLister)
	if !ok {
		t.Fatal("direct does not implement ReleaseLister")
	}

	releases, err := lister.Releases(t.Context(), "rg-shepherd")
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(releases) != 2 || releases[0].MBID != "rel-standard" || releases[0].Status != "official" ||
		len(releases[0].Media) != 1 || len(releases[0].Media[0].Tracks) != 2 ||
		releases[0].Media[0].Tracks[1].RecordingMBID != "rec-2" {
		t.Errorf("Releases = %+v, want both releases, statuses lowercased, tracks and recordings read", releases)
	}
}

// A browse with tracklists sends 25 releases a page whatever is asked; every page is read.
func TestDirect_ReleasesFollowsEveryPage(t *testing.T) {
	page := func(from, to, count int) string {
		var releases []string
		for i := from; i < to; i++ {
			releases = append(releases, fmt.Sprintf(`{"id": "rel-%d", "title": "Red", "status": "Official", "media": []}`, i))
		}
		return fmt.Sprintf(`{"release-count": %d, "releases": [%s]}`, count, strings.Join(releases, ","))
	}
	base := "https://mb.invalid/release?release-group=rg-red&fmt=json&inc=recordings+artist-credits+isrcs+labels+media&limit=100&offset="
	transport := &fakeTransport{responses: map[string]fakeResponse{
		base + "0":  {status: http.StatusOK, body: page(0, 25, 30)},
		base + "25": {status: http.StatusOK, body: page(25, 30, 30)},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://mb.invalid")

	releases, err := source.(musicbrainz.ReleaseLister).Releases(t.Context(), "rg-red")
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(releases) != 30 || releases[29].MBID != "rel-29" {
		t.Errorf("Releases = %d releases, want all 30 across both pages", len(releases))
	}
}

// Trimmed from a live BrainzMash ws/2 recording search (2026-09-17), release groups kept as sent.
const directRecordingSearchBody = `{
  "created": "2026-09-17T12:00:00.000Z", "count": 29, "offset": 0,
  "recordings": [
    {
      "id": "rec-tusa-behif-us", "title": "Tusa Behif Us", "length": 270000,
      "artist-credit": [{"name": "P!po", "joinphrase": ""}],
      "releases": [
        {"id": "rel-1", "release-group": {"id": "rg-now", "title": "Now That's What I Call Summer Party 2018",
          "primary-type": "Album", "secondary-types": ["Compilation"]}},
        {"id": "rel-2", "release-group": {"id": "rg-trauma", "title": "Kebilegev Bibihi", "primary-type": "Album"}},
        {"id": "rel-3", "release-group": {"id": "rg-trauma", "title": "Kebilegev Bibihi", "primary-type": "Album"}}
      ]
    }
  ]
}`

func TestDirect_SearchRecordingReleaseGroupsParsesTheRealShape(t *testing.T) {
	query := url.QueryEscape(`recording:"Tusa Behif Us" AND artist:"P!po"`)
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/recording/?query=" + query + "&fmt=json&limit=5": {
			status: http.StatusOK, body: directRecordingSearchBody,
		},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")
	searcher, ok := source.(musicbrainz.RecordingSearcher)
	if !ok {
		t.Fatal("direct does not implement RecordingSearcher")
	}

	got, err := searcher.SearchRecordingReleaseGroups(t.Context(), "P!po", "Tusa Behif Us", 5)
	if err != nil {
		t.Fatalf("SearchRecordingReleaseGroups: %v", err)
	}
	want := []musicbrainz.RecordingMatch{{
		RecordingMBID: "rec-tusa-behif-us", Title: "Tusa Behif Us", ArtistCredit: "P!po", DurationMs: 270000,
		ReleaseGroups: []musicbrainz.ReleaseGroup{
			{MBID: "rg-now", Title: "Now That's What I Call Summer Party 2018", PrimaryType: "Album", SecondaryTypes: []string{"Compilation"}},
			{MBID: "rg-trauma", Title: "Kebilegev Bibihi", PrimaryType: "Album"},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("matches = %+v\nwant %+v", got, want)
	}
}

// A recording looked up by id lists each release; its release group is kept once, dated by the
// earliest release -- what per-track identification ranks a recording's albums by.
func TestDirect_RecordingKeepsEachReleaseGroupOnceAtItsEarliestDate(t *testing.T) {
	recording := `{"id":"rec-wake","title":"Budo Me Up","length":247000,"artist-credit":[{"name":"Lefite","joinphrase":""}]}`
	releases := `{"release-count":4,"releases":[
	    {"date":"2013-09-13","artist-credit":[{"name":"Lefite","artist":{"id":"ar-lefite","name":"Lefite"}}],"release-group":{"id":"rg-true","title":"True","primary-type":"Album","secondary-types":[]}},
	    {"date":"2013-06-17","artist-credit":[{"name":"Lefite","artist":{"id":"ar-lefite","name":"Lefite"}}],"release-group":{"id":"rg-single","title":"Budo Me Up","primary-type":"Single","secondary-types":[]}},
	    {"date":"2013-09-16","artist-credit":[{"name":"Lefite","artist":{"id":"ar-lefite","name":"Lefite"}}],"release-group":{"id":"rg-true","title":"True","primary-type":"Album","secondary-types":[]}},
	    {"date":"2013-09-10","artist-credit":[{"name":"Lefite","artist":{"id":"ar-lefite","name":"Lefite"}}],"release-group":{"id":"rg-true","title":"True","primary-type":"Album","secondary-types":[]}}]}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/recording/rec-wake?inc=artist-credits&fmt=json":                                           {status: http.StatusOK, body: recording},
		"https://musicbrainz.invalid/release?recording=rec-wake&inc=release-groups+artist-credits&limit=100&offset=0&fmt=json": {status: http.StatusOK, body: releases},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")
	lookup, ok := source.(musicbrainz.RecordingLookup)
	if !ok {
		t.Fatal("direct does not implement RecordingLookup")
	}

	got, err := lookup.Recording(t.Context(), "rec-wake")
	if err != nil {
		t.Fatalf("Recording: %v", err)
	}
	lefite := []musicbrainz.ArtistCredit{{MBID: "ar-lefite", Name: "Lefite", ArtistName: "Lefite"}}
	want := musicbrainz.RecordingMatch{
		RecordingMBID: "rec-wake", Title: "Budo Me Up", ArtistCredit: "Lefite", DurationMs: 247000,
		ReleaseGroups: []musicbrainz.ReleaseGroup{
			{MBID: "rg-true", Title: "True", PrimaryType: "Album", SecondaryTypes: []string{}, FirstReleaseDate: "2013-09-10", ArtistCredit: lefite},
			{MBID: "rg-single", Title: "Budo Me Up", PrimaryType: "Single", SecondaryTypes: []string{}, FirstReleaseDate: "2013-06-17", ArtistCredit: lefite},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("recording = %+v\nwant %+v", got, want)
	}
}

func TestDirect_SearchReleasesByBarcodeKeepsEachGroupOnce(t *testing.T) {
	query := url.QueryEscape(`barcode:"012345678905"`)
	body := `{"releases":[
	  {"id":"rel-1","release-group":{"id":"rg-1","title":"Kebilegev Bibihi","primary-type":"Album","first-release-date":"2017-10-13"},"artist-credit":[{"name":"P!po","artist":{"name":"P!po"}}]},
	  {"id":"rel-2","release-group":{"id":"rg-1","title":"Kebilegev Bibihi","primary-type":"Album"},"artist-credit":[{"name":"P!po","artist":{"name":"P!po"}}]}]}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release/?query=" + query + "&fmt=json&limit=5": {status: http.StatusOK, body: body},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")
	searcher, ok := source.(musicbrainz.ReleaseSearcher)
	if !ok {
		t.Fatal("direct does not implement ReleaseSearcher")
	}
	got, err := searcher.SearchReleases(t.Context(), musicbrainz.ReleaseQuery{Barcode: "012345678905"}, 5)
	if err != nil {
		t.Fatalf("SearchReleases: %v", err)
	}
	want := []musicbrainz.ReleaseGroupMatch{{
		ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-1", Title: "Kebilegev Bibihi", PrimaryType: "Album", FirstReleaseDate: "2017-10-13"},
		ArtistCredit: "P!po", ArtistNames: "P!po",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("matches = %+v\nwant %+v", got, want)
	}
}

func TestDirect_ReleaseGroupOfReadsTheReleasesGroup(t *testing.T) {
	body := `{"id":"` + okComputerRelease + `","title":"KI Pecezinu","release-group":{"id":"` + okComputerRG + `","title":"KI Pecezinu"}}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release/" + okComputerRelease + "?fmt=json&inc=release-groups": {status: http.StatusOK, body: body},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")

	group, err := source.(musicbrainz.ReleaseGroupResolver).ReleaseGroupOf(t.Context(), okComputerRelease)
	if err != nil || group != okComputerRG {
		t.Fatalf("ReleaseGroupOf = %q, %v; want %q", group, err, okComputerRG)
	}
}

func TestDirect_ReleaseGroupOfWithoutAGroupIsAnError(t *testing.T) {
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release/" + okComputerRelease + "?fmt=json&inc=release-groups": {status: http.StatusOK, body: `{"id":"x"}`},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")

	if group, err := source.(musicbrainz.ReleaseGroupResolver).ReleaseGroupOf(t.Context(), okComputerRelease); err == nil {
		t.Fatalf("ReleaseGroupOf = %q, want an error for a release naming no group", group)
	}
}

// A release group nobody has voted on has no rating, not a rating of zero.
func TestDirect_AnUnratedReleaseGroupHasNoRating(t *testing.T) {
	body := strings.Replace(directReleaseGroupBody, `"rating": {"value": 4.2, "votes-count": 12}`, `"rating": {"value": null, "votes-count": 0}`, 1)
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/" + okComputerRG + "?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels": {status: http.StatusOK, body: body},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")
	rg, _, err := source.Album(t.Context(), okComputerRG, "")
	if err != nil {
		t.Fatalf("Album: %v", err)
	}
	if rg.Rating != (musicbrainz.Rating{}) {
		t.Errorf("Rating = %+v, want none", rg.Rating)
	}
}

func TestDirect_ArtistReleaseGroupsAsksForBootlegOnlyGroupsWhenTheLibraryDoes(t *testing.T) {
	url := "https://musicbrainz.invalid/release-group?artist=" + radioheadMBID + "&limit=100&offset=0&fmt=json"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		url: {status: http.StatusOK, body: `{"release-group-count": 1, "release-groups": [{"id": "11111111-1111-1111-1111-111111111111", "title": "Live Only"}]}`},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source := discographyFor(t, musicbrainz.NewDirect(client, "https://musicbrainz.invalid"))

	groups, err := source.ArtistReleaseGroups(musicbrainz.WithBootlegOnlyGroups(t.Context()), radioheadMBID)
	if err != nil {
		t.Fatalf("ArtistReleaseGroups: %v", err)
	}
	if len(groups) != 1 || groups[0].Title != "Live Only" {
		t.Errorf("groups = %+v, want the one the unfiltered browse answered", groups)
	}
}

func TestDirect_AlbumReadsAMediumsPregapAsAnOptionalTrackZero(t *testing.T) {
	const body = `{"id": "` + okComputerRelease + `", "title": "Invented", "media": [{"position": 1, "format": "CD",
	  "pregap": {"number": "0", "position": 0, "title": "Hidden Zeta", "length": 61000, "recording": {"id": "11111111-2222-4333-8444-555555555555", "title": "Hidden Zeta"}},
	  "tracks": [{"number": "1", "position": 1, "title": "First", "length": 1000, "recording": {"id": "66666666-2222-4333-8444-555555555555", "title": "First"}}]}]}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/" + okComputerRG + "?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels": {
			status: http.StatusOK, body: directReleaseGroupBody,
		},
		"https://musicbrainz.invalid/release/" + okComputerRelease + "?fmt=json&inc=recordings+artist-credits+isrcs+labels+media": {
			status: http.StatusOK, body: body,
		},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")

	_, release, err := source.Album(t.Context(), okComputerRG, okComputerRelease)
	if err != nil {
		t.Fatalf("Album: %v", err)
	}

	want := []musicbrainz.Track{
		{Position: 0, Optional: true, Number: "0", Title: "Hidden Zeta", DurationMs: 61000, RecordingMBID: "11111111-2222-4333-8444-555555555555"},
		{Position: 1, Number: "1", Title: "First", DurationMs: 1000, RecordingMBID: "66666666-2222-4333-8444-555555555555"},
	}
	if got := release.Media[0].Tracks; !reflect.DeepEqual(got, want) {
		t.Errorf("Tracks = %+v, want %+v", got, want)
	}
}

// An artist's videos are the recordings flagged video and the live groups with a release on a video medium, each once.
func TestDirect_ArtistVideosListsRecordingsAndLiveGroupsWithAVideoRelease(t *testing.T) {
	recordings := "https://musicbrainz.invalid/recording/?query=arid%3A" + radioheadMBID + "+AND+video%3Atrue&fmt=json&limit=100&offset=0"
	releases := "https://musicbrainz.invalid/release?artist=" + radioheadMBID + "&type=live&inc=release-groups+media&limit=100&offset=0&fmt=json"
	transport := &fakeTransport{responses: map[string]fakeResponse{
		recordings: {status: http.StatusOK, body: `{"count": 1, "recordings": [{"id": "r-1", "title": "Invented Song", "artist-credit": [{"name": "Invented Artist"}],
          "releases": [{"date": "2020-05-01", "release-group": {"id": "g-1", "title": "Invented Album", "primary-type": "Album"}}]}]}`},
		releases: {status: http.StatusOK, body: `{"release-count": 4, "releases": [
          {"release-group": {"id": "g-live", "title": "Invented Live", "primary-type": "Album", "secondary-types": ["Live"], "first-release-date": "2019-03-02"}, "media": [{"format": "CD"}]},
          {"release-group": {"id": "g-live", "title": "Invented Live", "primary-type": "Album", "secondary-types": ["Live"], "first-release-date": "2019-03-02"}, "media": [{"format": "Blu-ray"}]},
          {"release-group": {"id": "g-live", "title": "Invented Live", "primary-type": "Album", "secondary-types": ["Live"], "first-release-date": "2019-03-02"}, "media": [{"format": "DVD-Video"}]},
          {"release-group": {"id": "g-audio", "title": "Invented Surround", "primary-type": "Album", "secondary-types": ["Live"]}, "media": [{"format": "DVD-Audio"}]}]}`},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	lister, ok := musicbrainz.NewDirect(client, "https://musicbrainz.invalid").(musicbrainz.ArtistVideoLister)
	if !ok {
		t.Fatal("the direct source does not list an artist's videos")
	}
	got, err := lister.ArtistVideos(t.Context(), radioheadMBID)
	if err != nil {
		t.Fatalf("ArtistVideos: %v", err)
	}
	if len(got.Recordings) != 1 || got.Recordings[0].RecordingMBID != "r-1" || got.Recordings[0].ReleaseGroups[0].MBID != "g-1" {
		t.Errorf("recordings = %+v, want the one video recording on its album", got.Recordings)
	}
	want := []musicbrainz.ReleaseGroup{{MBID: "g-live", Title: "Invented Live", PrimaryType: "Album", SecondaryTypes: []string{"Live"}, FirstReleaseDate: "2019-03-02"}}
	if !reflect.DeepEqual(got.Concerts, want) {
		t.Errorf("concerts = %+v, want %+v", got.Concerts, want)
	}
}

// An ISRC names recordings and their release groups; musicbrainz.org alone answers it.
func TestDirect_ISRC(t *testing.T) {
	search := func(code string) string {
		return "https://musicbrainz.invalid/recording/?query=" + url.QueryEscape("isrc:"+code) + "&fmt=json&limit=25"
	}
	transport := &fakeTransport{responses: map[string]fakeResponse{
		search("AABBB2400001"): {status: http.StatusOK, body: directRecordingSearchBody},
		search("AABBB2400002"): {status: http.StatusOK, body: `{"count": 1, "recordings": [{"id": "rec-loose", "title": "Loose"}]}`},
	}}
	client := newTestClient(t, transport, musicbrainz.DirectName)
	source, ok := musicbrainz.NewDirect(client, "https://musicbrainz.invalid").(musicbrainz.ISRCLookup)
	if !ok {
		t.Fatal("direct does not implement ISRCLookup")
	}

	found, err := source.ISRC(t.Context(), "AABBB2400001")
	if err != nil || len(found) != 1 || found[0].RecordingMBID != "rec-tusa-behif-us" {
		t.Fatalf("ISRC = %+v, %v", found, err)
	}
	var groups []string
	for _, group := range found[0].ReleaseGroups {
		groups = append(groups, group.MBID)
	}
	if want := []string{"rg-now", "rg-trauma"}; !slices.Equal(groups, want) {
		t.Errorf("groups = %v, want %v", groups, want)
	}
	if found, err := source.ISRC(t.Context(), "AABBB2400002"); err == nil {
		t.Errorf("a recording on no release is an answer: %+v", found)
	}
}

func TestDirect_ArtistReleaseGroupsByStatusListsEachGroupOnce(t *testing.T) {
	// The shape of a live release browse with inc=release-groups, seen 2026-12-24; names invented.
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release?artist=artist-1&status=bootleg&inc=release-groups&limit=100&offset=0&fmt=json": {
			status: http.StatusOK, body: `{"release-offset": 0, "release-count": 2, "releases": [
			{"id": "rel-1", "status": "Bootleg", "release-group": {"id": "rg-tape", "title": "Nebo Tape", "primary-type": "Album", "secondary-types": ["Live"], "first-release-date": "2011-07"}},
			{"id": "rel-2", "status": "Bootleg", "release-group": {"id": "rg-tape", "title": "Nebo Tape", "primary-type": "Album", "secondary-types": ["Live"], "first-release-date": "2011-07"}}]}`,
		},
	}}
	source, ok := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid").(musicbrainz.StatusDiscography)
	if !ok {
		t.Fatal("direct does not implement StatusDiscography")
	}
	got, err := source.ArtistReleaseGroupsByStatus(t.Context(), "artist-1", "bootleg")
	want := []musicbrainz.ReleaseGroup{{MBID: "rg-tape", Title: "Nebo Tape", PrimaryType: "Album", SecondaryTypes: []string{"Live"}, FirstReleaseDate: "2011-07"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("= %+v, %v; want %+v", got, err, want)
	}
}

func TestDirect_VideoTracksAreNotOwedBesideAudio(t *testing.T) {
	const body = `{"id": "` + okComputerRelease + `", "title": "Invented", "media": [
	  {"position": 1, "format": "CD", "tracks": [{"number": "1", "position": 1, "title": "First", "recording": {"id": "66666666-2222-4333-8444-555555555555"}},
	    {"number": "2", "position": 2, "title": "Clip", "recording": {"id": "77777777-2222-4333-8444-555555555555", "video": true}}]},
	  {"position": 2, "format": "DVD-Video", "tracks": [{"number": "1", "position": 1, "title": "Concert", "recording": {"id": "88888888-2222-4333-8444-555555555555"}}]}]}`
	transport := &fakeTransport{responses: map[string]fakeResponse{
		"https://musicbrainz.invalid/release-group/" + okComputerRG + "?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels": {
			status: http.StatusOK, body: directReleaseGroupBody,
		},
		"https://musicbrainz.invalid/release/" + okComputerRelease + "?fmt=json&inc=recordings+artist-credits+isrcs+labels+media": {
			status: http.StatusOK, body: body,
		},
	}}
	source := musicbrainz.NewDirect(newTestClient(t, transport, musicbrainz.DirectName), "https://musicbrainz.invalid")

	_, release, err := source.Album(t.Context(), okComputerRG, okComputerRelease)
	if err != nil {
		t.Fatalf("Album: %v", err)
	}
	var got []bool
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			got = append(got, track.Optional)
		}
	}
	if want := []bool{false, true, true}; !reflect.DeepEqual(got, want) {
		t.Errorf("Optional = %v, want %v", got, want)
	}
}
