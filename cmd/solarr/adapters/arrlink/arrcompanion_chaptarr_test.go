package arrlink

import (
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

var chaptarrShelf = []arrimport.BookName{{Provider: "hardcover", ID: "12"}}

func TestCompanionChaptarr_AddsTheWantedFormatWithItsOwnProfilesAndFolder(t *testing.T) {
	answers := map[string]string{
		"/api/v1/author": `[{"id":1,"ebookQualityProfileId":2,"ebookMetadataProfileId":3,"ebookRootFolderPath":"/books",` +
			`"audiobookQualityProfileId":4,"audiobookMetadataProfileId":5,"audiobookRootFolderPath":"/audio"}]`,
		"/api/v1/book/lookup": `[{"mediaType":"ebook","foreignBookId":"hc:12","title":"E","author":{}},` +
			`{"mediaType":"audiobook","foreignBookId":"hc:99","title":"Other"},{"mediaType":"audiobook","foreignBookId":"hc:12","title":"A","author":{}}]`,
	}
	arr := &scriptedArr{answers: answers}
	added := apiserver.AddedWork{Kind: "audiobook", Monitored: true, Search: true}
	id, err := (ArrSync{}).companionChaptarr(t.Context(), lidarrOver(arr).Readarr(), chaptarrShelf, added)
	if err != nil || id != 5 {
		t.Fatalf("id %d, error %v", id, err)
	}
	for _, want := range []string{"POST /api/v1/book", `"title":"A"`, `"mediaType":"audiobook"`, `"audiobookQualityProfileId":4`, `"audiobookMetadataProfileId":5`,
		`"audiobookRootFolderPath":"/audio"`, `"audiobookMonitored":true`, `"searchForNewBook":true`} {
		if !strings.Contains(arr.joined(), want) {
			t.Errorf("writes = %s, want %s", arr.joined(), want)
		}
	}
	if strings.Contains(arr.joined(), "ebook") {
		t.Errorf("writes = %s, want nothing of the other format", arr.joined())
	}

	// No author with the format's profiles: another format's must not stand in.
	bare := &scriptedArr{answers: map[string]string{"/api/v1/author": `[{"id":1,"ebookQualityProfileId":2,"ebookMetadataProfileId":3,"ebookRootFolderPath":"/books"}]`, "/api/v1/book/lookup": answers["/api/v1/book/lookup"]}}
	if _, err := (ArrSync{}).companionChaptarr(t.Context(), lidarrOver(bare).Readarr(), chaptarrShelf, added); err == nil || bare.joined() != "" {
		t.Errorf("error %v, writes %q; want an error and no write", err, bare.joined())
	}
}

func TestCompanionChaptarr_MonitorsTheHeldBookOfTheFormat(t *testing.T) {
	arr := &scriptedArr{answers: map[string]string{
		"/api/v1/book/lookup": `[{"id":7,"mediaType":"ebook","foreignBookId":"hc:12"},{"id":8,"mediaType":"audiobook","foreignBookId":"hc:12"}]`,
		"/api/v1/book/7":      `{"id":7,"mediaType":"ebook","ebookMonitored":false}`,
	}}
	id, err := (ArrSync{}).companionChaptarr(t.Context(), lidarrOver(arr).Readarr(), chaptarrShelf, apiserver.AddedWork{Kind: "book", Monitored: true})
	if err != nil || id != 7 {
		t.Fatalf("id %d, error %v", id, err)
	}
	if len(arr.writes) != 1 || !strings.HasPrefix(arr.writes[0], "PUT /api/v1/book/7 ") || !strings.Contains(arr.writes[0], `"ebookMonitored":true`) {
		t.Errorf("writes = %v, want only the ebook's flag set", arr.writes)
	}
	quiet := &scriptedArr{answers: arr.answers}
	if _, err := (ArrSync{}).companionChaptarr(t.Context(), lidarrOver(quiet).Readarr(), chaptarrShelf, apiserver.AddedWork{Kind: "book"}); err != nil || quiet.joined() != "" {
		t.Errorf("an unmonitored add wrote %q (%v), want nothing", quiet.joined(), err)
	}
}

func TestAddedSendsABookToTheChaptarrOfItsLibraryAndNotPastAReadarr(t *testing.T) {
	cache := newSetupCache(t)
	cipher, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	if err := cache.SetSolarrMode(t.Context(), clock.NewFakeAtEpoch(), settings.ModeArrCompanion); err != nil {
		t.Fatal(err)
	}
	library1, err := cache.CreateCategory(t.Context(), "book", "Books", 1)
	if err != nil {
		t.Fatal(err)
	}
	library2, err := cache.CreateCategory(t.Context(), "audiobook", "Listening", 2)
	if err != nil {
		t.Fatal(err)
	}
	books, audio := library1.ID, library2.ID
	for _, one := range []settings.ArrInstanceRequest{
		{App: settings.ArrAppReadarr, Name: "R", BaseURL: "http://readarr.local", Enabled: true, CategoryID: &books},
		{App: settings.ArrAppChaptarr, Name: "C", BaseURL: "http://chaptarr.local", Enabled: true, CategoryID: &audio},
	} {
		if _, err := cache.CreateArrInstance(t.Context(), one, secrets.Secret("k"), 1); err != nil {
			t.Fatal(err)
		}
	}
	opened := adaptertest.NewLibrary(t)
	ids, err := library.NewIdentity(opened).ResolveWorks(t.Context(), time.Unix(1_700_000_000, 0), []library.WorkLink{
		{Provider: "hardcover", ExternalID: "12", Confidence: 1, Work: library.WorkIdentity{MediaType: "audiobook", CanonicalTitle: "The Quiet Pier", SortTitle: "Quiet Pier"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	arr := &scriptedArr{answers: map[string]string{
		"/api/v1/book/lookup": `[{"id":8,"mediaType":"audiobook","foreignBookId":"hc:12"}]`,
		"/api/v1/book/8":      `{"id":8,"mediaType":"audiobook","audiobookMonitored":false}`,
	}}
	sync := ArrSync{Cache: cache, Identity: library.NewIdentity(opened), Links: library.NewArrLinks(opened),
		Lidarr: func(string, string) arrimport.LidarrClient { return lidarrOver(arr) }}
	added := apiserver.AddedWork{WorkID: ids[0], CategoryID: audio, Kind: "audiobook", Provider: "hardcover", ExternalID: "12", Title: "The Quiet Pier", Monitored: true}
	if err := sync.Added(t.Context(), added); err != nil {
		t.Fatal(err)
	}
	if len(arr.writes) != 1 || !strings.HasPrefix(arr.writes[0], "PUT /api/v1/book/8 ") {
		t.Errorf("writes = %v, want Chaptarr's book 8 monitored", arr.writes)
	}
	// The other library is the Readarr's: nothing of a Hardcover book goes to either.
	arr.writes = nil
	added.CategoryID = books
	if err := sync.Added(t.Context(), added); err != nil || arr.joined() != "" {
		t.Errorf("writes %q, %v; want the Readarr's library left alone", arr.joined(), err)
	}
}
