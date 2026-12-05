package book

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/spokenword"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

const dramaGroupID = "11111111-2222-3333-4444-555555555555"

type fakeSpokenReleases struct{ searched []string }

func (f *fakeSpokenReleases) matches() []musicbrainz.ReleaseGroupMatch {
	return []musicbrainz.ReleaseGroupMatch{
		{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: dramaGroupID, Title: "Folge 007: The Lantern Cellar", FirstReleaseDate: "1984-05-01"}, ArtistCredit: "The Lantern Detectives"},
		{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "aaaaaaaa-0000-0000-0000-000000000001", Title: "Lantern Songs"}, ArtistCredit: "The Lantern Detectives"},
	}
}

func (f *fakeSpokenReleases) Search(_ context.Context, _ musicbrainz.Priority, artist, title string, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	f.searched = append(f.searched, artist+"|"+title)
	return f.matches(), nil
}

func (f *fakeSpokenReleases) SearchByQuery(_ context.Context, _ musicbrainz.Priority, query string, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	f.searched = append(f.searched, query)
	return f.matches(), nil
}

func (f *fakeSpokenReleases) Album(context.Context, musicbrainz.Priority, string, string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	return musicbrainz.ReleaseGroup{MBID: dramaGroupID, Title: "Folge 7", SecondaryTypes: []string{"Audio drama"}, ArtistCredit: []musicbrainz.ArtistCredit{{Name: "The Lantern Detectives"}}}, musicbrainz.Release{}, nil
}

func TestSearchMusicBrainz_OffersOnlySpokenReleaseGroupsAsAudiobooks(t *testing.T) {
	service := Service{Format: Audiobook, MusicBrainz: &fakeSpokenReleases{}}
	got, err := service.searchMusicBrainz(t.Context(), "lantern folge 7", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []Candidate{{
		IDs: IDs{MusicBrainz: dramaGroupID}, Title: "Folge 007: The Lantern Cellar", Author: "The Lantern Detectives", Year: 1984,
		Cover: "https://coverartarchive.org/release-group/" + dramaGroupID + "/front-250", Traits: media.Traits{Genres: []string{"Drama", "Radio Play"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %+v, want %+v", got, want)
	}
}

func TestFromMusicBrainz_TheEpisodeNumberIsThePositionInTheArtistsSeries(t *testing.T) {
	book := FromMusicBrainz(musicbrainz.ReleaseGroup{MBID: dramaGroupID, Title: "Folge 007: The Lantern Cellar", FirstReleaseDate: "1984"}, "The Lantern Detectives", spokenword.Verdict{Spoken: true, ForChildren: true})
	if book.Series == nil || *book.Series != (Series{Key: "The Lantern Detectives", Name: "The Lantern Detectives", Position: "7"}) {
		t.Errorf("series = %+v", book.Series)
	}
	if !reflect.DeepEqual(book.Genres, []string{"Drama", "Radio Play", "Children's"}) || book.Authors()[0] != "The Lantern Detectives" || book.IDs.MusicBrainz != dramaGroupID {
		t.Errorf("book = %+v", book)
	}
}

func TestSearchOrderFor_ANumberedEpisodeAsksMusicBrainzFirstEvenInALibraryThatLacksIt(t *testing.T) {
	on := func() bool { return true }
	service := Service{Format: Audiobook, MusicBrainz: &fakeSpokenReleases{}, MusicBrainzOn: on, PriorityFor: func(int64) []string {
		return []string{settings.SourceWikidata, settings.BookSourceAudible}
	}}
	if got, want := service.searchOrderFor(1, "Folge 7"), []string{settings.SourceMusicBrainz}; !reflect.DeepEqual(got[:1], want) {
		t.Errorf("numbered order = %v, want MusicBrainz first", got)
	}
	if got := service.searchOrderFor(1, "Lantern Cellar"); slicesContain(got, settings.SourceMusicBrainz) {
		t.Errorf("an unnumbered query asked MusicBrainz in a library that lacks it: %v", got)
	}
	service.MusicBrainzOn = func() bool { return false }
	if got := service.searchOrderFor(1, "Folge 7"); slicesContain(got, settings.SourceMusicBrainz) {
		t.Errorf("a switched-off MusicBrainz was asked: %v", got)
	}
}

func TestNamedIDs_AMusicBrainzReleaseGroupNamesAnAudiobookOnly(t *testing.T) {
	if ids, ok := Audiobook.NamedIDs(ProviderMusicBrainz, dramaGroupID); !ok || ids.MusicBrainz != dramaGroupID {
		t.Errorf("audiobook = %+v, %v", ids, ok)
	}
	if _, ok := Ebook.NamedIDs(ProviderMusicBrainz, dramaGroupID); ok {
		t.Error("an ebook library took a release group")
	}
	if _, ok := Audiobook.NamedIDs(ProviderMusicBrainz, "not-an-id"); ok {
		t.Error("a malformed id was taken")
	}
	if provider, id := Audiobook.CandidateID(IDs{MusicBrainz: dramaGroupID}); provider != "musicbrainz:release-group:audiobook" || id != dramaGroupID {
		t.Errorf("candidate id = %q %q", provider, id)
	}
}

func slicesContain(names []string, name string) bool {
	for _, each := range names {
		if each == name {
			return true
		}
	}
	return false
}

func TestFetchFor_AReleaseGroupIdIsReadFromMusicBrainzEvenWhenTheLibraryLacksTheSource(t *testing.T) {
	service := Service{Format: Audiobook, MusicBrainz: &fakeSpokenReleases{}, MusicBrainzOn: func() bool { return true },
		PriorityFor: func(int64) []string { return []string{settings.BookSourceAudible} }}
	book, err := service.FetchFor(t.Context(), 7, IDs{MusicBrainz: dramaGroupID}, Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if book.Title != "Folge 7" || book.IDs.MusicBrainz != dramaGroupID || book.Series == nil || book.Series.Position != "7" {
		t.Errorf("book = %+v", book)
	}
}
