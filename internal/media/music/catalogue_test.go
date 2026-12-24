package music_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/deezer"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

type fakeCatalogue struct {
	artists   []deezer.ArtistHit
	albums    map[int64][]deezer.Entry
	pressings map[int64]deezer.Pressing
	down      error
}

func (f *fakeCatalogue) SearchArtists(context.Context, string) ([]deezer.ArtistHit, error) {
	return f.artists, f.down
}

func (f *fakeCatalogue) ArtistAlbums(_ context.Context, id int64) ([]deezer.Entry, error) {
	return f.albums[id], f.down
}

func (f *fakeCatalogue) Pressing(_ context.Context, id int64) (deezer.Pressing, error) {
	pressing, ok := f.pressings[id]
	if !ok {
		return deezer.Pressing{}, deezer.ErrNotFound
	}
	return pressing, f.down
}

type releasingSource struct {
	fakeDiscographySource
	releases []musicbrainz.Release
}

func (r *releasingSource) Releases(context.Context, string) ([]musicbrainz.Release, error) {
	return r.releases, nil
}

func entry(id int64, title, kind, date string) deezer.Entry {
	return deezer.Entry{ID: id, Title: title, RecordType: kind, ReleaseDate: date}
}

func TestLacking_LeavesOutWhatMusicBrainzListsUnderAnotherSpelling(t *testing.T) {
	known := []musicbrainz.ReleaseGroup{{Title: "Nebo", PrimaryType: "Album"}, {Title: "Tora", PrimaryType: "Single"}, {Title: "Mel", PrimaryType: "Single"}}
	got := music.Lacking(known, []deezer.Entry{
		entry(1, "Nebo (Deluxe Edition)", "album", "2001-01-01"),
		entry(2, "NEBO - 2011 Remaster", "album", "2011-01-01"),
		entry(3, "Nebo", "single", "2001-01-01"),
		entry(4, "Tora", "album", "2002-01-01"),
		entry(5, "Tora", "ep", "2002-01-01"),
		entry(6, "Vakor", "album", "2003-01-01"),
		entry(7, "Vakor (Remastered)", "album", "2013-01-01"),
		entry(8, "Nebo (Live)", "album", "2004-01-01"),
		// Deezer calls a single with extra tracks an EP.
		entry(9, "Mel", "ep", "2005-01-01"),
	})
	var ids []int64
	for _, one := range got {
		ids = append(ids, one.ID)
	}
	// A single and an album of one name are two releases; a live album is another recording.
	if want := []int64{3, 4, 6, 8}; !slices.Equal(ids, want) {
		t.Errorf("lacking %v, want %v", ids, want)
	}
}

func catalogueFollowing(t *testing.T, catalogue *fakeCatalogue, source musicbrainz.Source) (music.Following, media.Follow, library.Desired, library.Identity) {
	t.Helper()
	following, opened := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music"})
	following.Catalogue = &music.Catalogue{Source: catalogue}
	following.Releases = following.Discography.(musicbrainz.Provider)
	following.Logger = slog.New(slog.DiscardHandler)
	follow := media.Follow{SubjectType: "person", SubjectID: artistWithID(t, opened, "artist-1"), CategoryID: 1}
	return following, follow, *following.Desired, following.Identity
}

func catalogueFixture() (*fakeCatalogue, *releasingSource) {
	catalogue := &fakeCatalogue{
		// The first namesake's albums share nothing with MusicBrainz, so it is another act.
		artists: []deezer.ArtistHit{{ID: 1, Name: "Katupoken"}, {ID: 2, Name: "Katupoken"}},
		albums: map[int64][]deezer.Entry{
			1: {entry(90, "Unrelated", "album", "2001-01-01")},
			2: {entry(10, "Nebo", "album", "2001-01-01"), entry(11, "Tora", "album", "2010-05-05")},
		},
		pressings: map[int64]deezer.Pressing{11: {
			Entry: entry(11, "Tora", "album", "2010-05-05"), UPC: "724384960650", Artist: "Katupoken",
			Tracks: []deezer.Track{{Disc: 1, Position: 1, Title: "A", Seconds: 100}, {Disc: 1, Position: 2, Title: "B", Seconds: 100}},
		}},
	}
	return catalogue, &releasingSource{fakeDiscographySource: fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{{MBID: "rg-nebo", Title: "Nebo", PrimaryType: "Album"}}}}
}

func TestFollowing_AReleaseMusicBrainzLacksIsFollowedAndLaterJoined(t *testing.T) {
	catalogue, source := catalogueFixture()
	following, follow, _, identity := catalogueFollowing(t, catalogue, source)

	candidates, err := following.FollowCandidates(t.Context(), follow)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"deezer:11", "rg-nebo"}) {
		t.Fatalf("candidates = %v, %v", got, err)
	}
	if candidates[0].Provider != music.ProviderCatalogueAlbum {
		t.Fatalf("provider = %q", candidates[0].Provider)
	}
	if err := following.AddFollowed(t.Context(), follow, candidates[0]); err != nil {
		t.Fatal(err)
	}
	added, found, err := identity.KnownWork(t.Context(), music.ProviderCatalogueAlbum, "deezer:11")
	if err != nil || !found {
		t.Fatalf("known work = %v, %v", found, err)
	}
	held, err := following.People.CatalogueWorksOfPerson(t.Context(), follow.SubjectID)
	want := []library.CatalogueWork{{WorkID: added.WorkID, Title: "Tora", Barcode: "724384960650", Year: 2010, Tracks: 2}}
	if err != nil || !slices.Equal(held, want) {
		t.Fatalf("held = %+v, %v; want %+v", held, err, want)
	}

	// MusicBrainz now lists the title, but with another track list: neither added a second time nor joined.
	source.groups = append(source.groups, musicbrainz.ReleaseGroup{MBID: "rg-tora", Title: "Tora", PrimaryType: "Album"})
	source.releases = []musicbrainz.Release{{MBID: "rel", Date: "2010", Media: []musicbrainz.Medium{{Tracks: make([]musicbrainz.Track, 7)}}}}
	later := follow
	later.SubjectID, later.CategoryID = follow.SubjectID, 1
	following.Discography = newProvider(t, source)
	following.Releases = following.Discography.(musicbrainz.Provider)
	candidates, err = following.FollowCandidates(t.Context(), later)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"rg-nebo"}) {
		t.Fatalf("an unproven MusicBrainz entry: candidates = %v, %v", got, err)
	}

	source.releases = []musicbrainz.Release{{MBID: "rel", Barcode: "724384960650", Media: []musicbrainz.Medium{{Tracks: make([]musicbrainz.Track, 7)}}}}
	following.Discography = newProvider(t, source)
	following.Releases = following.Discography.(musicbrainz.Provider)
	candidates, err = following.FollowCandidates(t.Context(), later)
	if err != nil || len(candidates) != 2 || candidates[1].ExternalID != "rg-tora" || !candidates[1].Held {
		t.Fatalf("after MusicBrainz proves it: %+v, %v; want rg-tora held", candidates, err)
	}
	joined, found, err := identity.KnownWork(t.Context(), music.ProviderReleaseGroup, "rg-tora")
	if err != nil || !found || joined.WorkID != added.WorkID {
		t.Errorf("joined work = %+v, %v, %v; want work %d", joined, found, err, added.WorkID)
	}
}

func TestFollowing_AFollowFromBeforeTakesNoBackCatalogueAndADeadSourceRemovesNothing(t *testing.T) {
	catalogue, source := catalogueFixture()
	following, follow, desired, _ := catalogueFollowing(t, catalogue, source)

	old := follow
	old.CatalogueSince = 1_700_000_000
	candidates, err := following.FollowCandidates(t.Context(), old)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"rg-nebo"}) {
		t.Errorf("a follow from before = %v, %v; want no release from 2010", got, err)
	}
	old.CatalogueSince = 1_200_000_000
	candidates, err = following.FollowCandidates(t.Context(), old)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"deezer:11", "rg-nebo"}) {
		t.Errorf("a release from after the start = %v, %v", got, err)
	}
	if err := following.AddFollowed(t.Context(), follow, candidates[0]); err != nil {
		t.Fatal(err)
	}
	before, err := desired.Get(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	catalogue.down = errors.New("deezer is down")
	candidates, err = following.FollowCandidates(t.Context(), follow)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"rg-nebo"}) {
		t.Errorf("with Deezer down = %v, %v; want the MusicBrainz list alone", got, err)
	}
	if after, err := desired.Get(t.Context(), 1); err != nil || after.Monitored != before.Monitored {
		t.Errorf("the wanted album changed: %+v, %v", after, err)
	}
}

func TestCatalogue_AnAlbumReadsAsAReleaseWithItsDiscs(t *testing.T) {
	catalogue, _ := catalogueFixture()
	group, release, err := music.Catalogue{Source: catalogue}.Album(t.Context(), "deezer:11")
	if err != nil || group.MBID != "deezer:11" || group.PrimaryType != "Album" || release.Barcode != "724384960650" ||
		len(release.Media) != 1 || len(release.Media[0].Tracks) != 2 || release.Media[0].Tracks[1].DurationMs != 100_000 {
		t.Errorf("Album = %+v %+v, %v", group, release, err)
	}
	for _, id := range []string{"deezer:404", "deezer:x"} {
		if _, _, err := (music.Catalogue{Source: catalogue}).Album(t.Context(), id); !errors.Is(err, musicbrainz.ErrNotFound) {
			t.Errorf("%s = %v, want ErrNotFound", id, err)
		}
	}
}

// newProvider is a provider with nothing cached, as a later day's sweep sees the source.
func newProvider(t *testing.T, source musicbrainz.Source) musicbrainz.Provider {
	t.Helper()
	following, _ := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music"})
	return following.Discography.(musicbrainz.Provider)
}
