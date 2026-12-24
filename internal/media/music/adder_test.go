package music_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

const (
	addedAlbumMBID  = "8f184be4-032b-48ce-8867-8d2ce10393a6"
	addedArtistMBID = "23b08710-7bb7-4218-8427-7da1bec037aa"
	addLibraryID    = 7
)

func newAdder(t *testing.T, source musicbrainz.Source) (music.Adder, library.Desired, library.People, library.Works) {
	t.Helper()
	opened, identity, _, provider, fake := newResolveFixture(t, source)
	profileID := int64(4)
	desired, people := library.NewDesired(opened), library.NewPeople(opened)
	adder := music.Adder{
		Provider: provider, Identity: identity, Desired: desired, People: people,
		Categories:       fakeCategories{addLibraryID: settings.Category{ID: addLibraryID, MediaType: string(music.MediaType), QualityProfileID: &profileID}},
		DefaultProfileID: 1, Clock: fake,
	}
	return adder, desired, people, library.NewWorks(opened)
}

func TestAdder_AnAlbumIsCreatedFromTheSourceWithItsArtistAndAWantedItemOnTheLibrarysProfile(t *testing.T) {
	source := &fakeSource{rg: musicbrainz.ReleaseGroup{
		MBID: addedAlbumMBID, Title: "Velvet Quarry",
		ArtistCredit: []musicbrainz.ArtistCredit{{MBID: addedArtistMBID, Name: "Orla Fenwick"}},
	}}
	adder, desired, people, works := newAdder(t, source)
	var searched []int64
	adder.SearchAlbum = func(_ context.Context, _, itemID int64) { searched = append(searched, itemID) }

	request := media.AddRequest{
		CategoryID: addLibraryID, UserID: 3, Kind: music.AddKindAlbum, Provider: music.ProviderReleaseGroup,
		ExternalID: addedAlbumMBID, Monitored: true, Search: true,
	}
	first, err := adder.AddWork(t.Context(), request)
	if err != nil {
		t.Fatalf("AddWork: %v", err)
	}
	want := media.AddResult{Kind: music.AddKindAlbum, WorkID: first.WorkID, Searching: true, Created: true}
	if first.WorkID == 0 || first != want {
		t.Fatalf("AddWork = %+v, want %+v with a real work id", first, want)
	}

	detail, err := works.Detail(t.Context(), first.WorkID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if detail.Work.CanonicalTitle != "Velvet Quarry" || detail.Work.MediaType != string(music.MediaType) {
		t.Errorf("work = %q (%s), want the source's title as music", detail.Work.CanonicalTitle, detail.Work.MediaType)
	}
	if _, found, err := people.FindByExternalID(t.Context(), music.ProviderArtist, addedArtistMBID); err != nil || !found {
		t.Errorf("credited artist found = %v, %v; want the album's artist recorded at once", found, err)
	}
	items, err := desired.AlbumItemsForWork(t.Context(), first.WorkID)
	if err != nil {
		t.Fatalf("AlbumItemsForWork: %v", err)
	}
	if len(items) != 1 || items[0].CategoryID != addLibraryID || items[0].ProfileID != 4 || items[0].Monitored != 1 {
		t.Fatalf("items = %+v, want one monitored item in library %d on its profile 4", items, addLibraryID)
	}
	if len(searched) != 1 || searched[0] != items[0].ID {
		t.Errorf("searched = %v, want the new item %d", searched, items[0].ID)
	}

	again, err := adder.AddWork(t.Context(), request)
	if err != nil {
		t.Fatalf("AddWork again: %v", err)
	}
	if again.WorkID != first.WorkID || again.Created {
		t.Errorf("second add = %+v, want work %d found, not created", again, first.WorkID)
	}
}

func TestAdder_RefusesWhatItCannotAdd(t *testing.T) {
	notFound := &fakeSource{err: &httpx.StatusError{Status: http.StatusNotFound}}
	adder, _, _, _ := newAdder(t, notFound)

	cases := []struct {
		name    string
		request media.AddRequest
		want    error
	}{
		{"a mistyped id", media.AddRequest{CategoryID: addLibraryID, Provider: music.ProviderReleaseGroup, ExternalID: "not-an-mbid"}, media.ErrUnknownCandidate},
		{"an id no source knows", media.AddRequest{CategoryID: addLibraryID, Provider: music.ProviderReleaseGroup, ExternalID: addedAlbumMBID}, media.ErrUnknownCandidate},
		{"another type's provider", media.AddRequest{CategoryID: addLibraryID, Provider: "tvdb", ExternalID: "121361"}, media.ErrInvalidAdd},
		{"an unknown library", media.AddRequest{CategoryID: 99, Provider: music.ProviderReleaseGroup, ExternalID: addedAlbumMBID}, media.ErrInvalidAdd},
	}
	for _, tc := range cases {
		if _, err := adder.AddWork(t.Context(), tc.request); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
		if tc.name == "a mistyped id" && notFound.calls != 0 {
			t.Errorf("a mistyped id reached the source %d times, want it refused before", notFound.calls)
		}
	}
	if _, err := adder.LookupWorks(t.Context(), media.AddLookup{CategoryID: addLibraryID, Query: "x"}); !errors.Is(err, media.ErrQueryTooShort) {
		t.Errorf("one-letter lookup: err = %v, want ErrQueryTooShort", err)
	}
}

// An album whose artists cannot be recorded is still added, and the failure is logged for the next refresh to mend.
func TestAdder_AnAlbumIsAddedAndTheFailureToCreditItsArtistsIsLogged(t *testing.T) {
	source := &fakeSource{rg: musicbrainz.ReleaseGroup{
		MBID: addedAlbumMBID, Title: "Velvet Quarry",
		ArtistCredit: []musicbrainz.ArtistCredit{{MBID: addedArtistMBID, Name: "Orla Fenwick"}},
	}}
	adder, _, _, _ := newAdder(t, source)
	unmigrated, err := store.Open(t.Context(), clock.NewFakeAtEpoch(), store.Config{Name: "library", Path: filepath.Join(t.TempDir(), "library.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unmigrated.Close() })
	adder.People = library.NewPeople(unmigrated)
	var logged bytes.Buffer
	adder.Logger = slog.New(slog.NewTextHandler(&logged, nil))

	result, err := adder.AddWork(t.Context(), media.AddRequest{
		CategoryID: addLibraryID, UserID: 3, Kind: music.AddKindAlbum, Provider: music.ProviderReleaseGroup, ExternalID: addedAlbumMBID, Monitored: true,
	})
	if err != nil || !result.Created {
		t.Fatalf("AddWork = %+v, %v; want the album added without its artists", result, err)
	}
	if line := logged.String(); !strings.Contains(line, "added album listed without all its artists") || !strings.Contains(line, "resolve "+addedArtistMBID) {
		t.Errorf("log = %q, want the artist failure named", line)
	}
}

func TestAdder_RefusesAnAudioDramaAndAnAudiobookButAddsAnAlbumOfSongs(t *testing.T) {
	for name, group := range map[string]musicbrainz.ReleaseGroup{
		"a secondary type": {MBID: addedAlbumMBID, Title: "The Lantern Keeper", SecondaryTypes: []string{"Audio drama"}},
		"a genre":          {MBID: addedAlbumMBID, Title: "The Lantern Keeper", Genres: []musicbrainz.Genre{{Name: "audiobook", Count: 3}}},
	} {
		adder, desired, _, _ := newAdder(t, &fakeSource{rg: group})
		_, err := adder.AddWork(t.Context(), media.AddRequest{CategoryID: addLibraryID, Kind: music.AddKindAlbum, Provider: music.ProviderReleaseGroup, ExternalID: addedAlbumMBID, Monitored: true})
		if !errors.Is(err, music.ErrSpokenWord) || !errors.Is(err, media.ErrInvalidAdd) {
			t.Errorf("%s: err = %v, want ErrSpokenWord, which is also an invalid add", name, err)
		}
		if items, _ := desired.AlbumItemsForWork(t.Context(), 1); len(items) != 0 {
			t.Errorf("%s: %d items were created, want none", name, len(items))
		}
	}
	songs := musicbrainz.ReleaseGroup{MBID: addedAlbumMBID, Title: "Velvet Quarry", SecondaryTypes: []string{"Live"}, Genres: []musicbrainz.Genre{{Name: "kids", Count: 1}}}
	adder, _, _, _ := newAdder(t, &fakeSource{rg: songs})
	if _, err := adder.AddWork(t.Context(), media.AddRequest{CategoryID: addLibraryID, Kind: music.AddKindAlbum, Provider: music.ProviderReleaseGroup, ExternalID: addedAlbumMBID, Monitored: true}); err != nil {
		t.Errorf("a live album for children: %v, want it added", err)
	}
}

type searchingSource struct {
	fakeSource
	found   []musicbrainz.ReleaseGroupMatch
	artists []musicbrainz.ArtistMatch
}

func (s *searchingSource) SearchReleaseGroupsByQuery(context.Context, string, int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return s.found, nil
}

func TestAdder_LookupMarksAnAudioDramaAndLeavesSongsUnmarked(t *testing.T) {
	source := &searchingSource{found: []musicbrainz.ReleaseGroupMatch{
		{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-songs", Title: "Velvet Quarry", SecondaryTypes: []string{"Live"}}},
		{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-drama", Title: "The Lantern Keeper", SecondaryTypes: []string{"Audio drama"}}},
		{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "rg-book", Title: "A Long Story", Genres: []musicbrainz.Genre{{Name: "audiobook"}}}},
	}}
	adder, _, _, _ := newAdder(t, source)
	got, err := adder.LookupWorks(t.Context(), media.AddLookup{CategoryID: addLibraryID, Kind: music.AddKindAlbum, Query: "story", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var refusals []string
	for _, candidate := range got {
		refusals = append(refusals, candidate.Refusal)
	}
	if want := []string{"", media.RefusalSpokenWord, media.RefusalSpokenWord}; !reflect.DeepEqual(refusals, want) {
		t.Errorf("refusals = %q, want %q", refusals, want)
	}
}

func TestAdder_LookupPutsStandInsBelowWhatWasAskedFor(t *testing.T) {
	found := func(mbid, title, credit string) musicbrainz.ReleaseGroupMatch {
		return musicbrainz.ReleaseGroupMatch{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: mbid, Title: title}, ArtistCredit: credit}
	}
	source := &searchingSource{found: []musicbrainz.ReleaseGroupMatch{
		found("rg-tribute", "Velvet Quarry", "The Fenwick Tribute Band"),
		found("rg-karaoke", "Velvet Quarry (Karaoke)", "Various Artists"),
		found("rg-again", "Velvet Quarry (Re-Recorded)", "Orla Fenwick"),
		found("rg-studio", "Velvet Quarry", "Orla Fenwick"),
		found("rg-covers", "Covers", "Orla Fenwick"),
	}}
	adder, _, _, _ := newAdder(t, source)
	order := func(query string) []string {
		got, err := adder.LookupWorks(t.Context(), media.AddLookup{CategoryID: addLibraryID, Kind: music.AddKindAlbum, Query: query, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, candidate := range got {
			ids = append(ids, candidate.ExternalID)
		}
		return ids
	}
	for query, want := range map[string][]string{
		"velvet quarry":         {"rg-studio", "rg-covers", "rg-tribute", "rg-karaoke", "rg-again"},
		"velvet quarry tribute": {"rg-tribute", "rg-studio", "rg-covers", "rg-karaoke", "rg-again"},
	} {
		if got := order(query); !reflect.DeepEqual(got, want) {
			t.Errorf("order for %q = %q, want %q", query, got, want)
		}
	}
}

func (s *searchingSource) SearchArtists(context.Context, string, int) ([]musicbrainz.ArtistMatch, error) {
	return s.artists, nil
}

func TestAdder_LookupPutsATributeArtistBelowTheArtist(t *testing.T) {
	source := &searchingSource{artists: []musicbrainz.ArtistMatch{
		{Artist: musicbrainz.Artist{MBID: "a-tribute", Name: "The Fenwicks", Disambiguation: "tribute act"}},
		{Artist: musicbrainz.Artist{MBID: "a-real", Name: "Orla Fenwick"}},
	}}
	adder, _, _, _ := newAdder(t, source)
	got, err := adder.LookupWorks(t.Context(), media.AddLookup{CategoryID: addLibraryID, Kind: music.AddKindArtist, Query: "fenwick", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{got[0].ExternalID, got[1].ExternalID}
	if want := []string{"a-real", "a-tribute"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("order = %q, want %q", ids, want)
	}
}
