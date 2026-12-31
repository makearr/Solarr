package music_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/deezer"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type fakeCatalogue struct {
	artists   []deezer.ArtistHit
	albums    map[int64][]deezer.Entry
	pressings map[int64]deezer.Pressing
	down      error
	calls     int
}

func (f *fakeCatalogue) SearchArtists(context.Context, string) ([]deezer.ArtistHit, error) {
	f.calls++
	return f.artists, f.down
}

func (f *fakeCatalogue) ArtistAlbums(_ context.Context, id int64) ([]deezer.Entry, error) {
	f.calls++
	return f.albums[id], f.down
}

func (f *fakeCatalogue) Pressing(_ context.Context, id int64) (deezer.Pressing, error) {
	f.calls++
	pressing, ok := f.pressings[id]
	if !ok {
		return deezer.Pressing{}, deezer.ErrNotFound
	}
	return pressing, f.down
}

type releasingSource struct {
	fakeDiscographySource
	releases []musicbrainz.Release
	barcodes map[string][]musicbrainz.ReleaseGroupMatch
	broken   error
}

func (r *releasingSource) SearchReleases(_ context.Context, query musicbrainz.ReleaseQuery, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return r.barcodes[query.Barcode], r.broken
}

func (r *releasingSource) Releases(context.Context, string) ([]musicbrainz.Release, error) {
	return r.releases, nil
}

func entry(id int64, title, kind, date string) deezer.Entry {
	return deezer.Entry{ID: id, Title: title, RecordType: kind, ReleaseDate: date}
}

func TestLacking_LeavesOutWhatMusicBrainzListsUnderAnotherSpelling(t *testing.T) {
	known := []musicbrainz.ReleaseGroup{{Title: "Nebo", PrimaryType: "Album"}, {Title: "Tora", PrimaryType: "Single"}, {Title: "Mel", PrimaryType: "Single"},
		{Title: "Zanuvode: The Best of Nebo", PrimaryType: "Album"}}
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
		entry(10, "Nebo (Winter Edition)", "album", "2006-01-01"),
		entry(11, "Mel (7’’ Edit)", "single", "2005-01-01"),
		entry(12, "Zanuvode", "album", "2007-01-01"),
		entry(13, "Mel (Acoustic Version)", "single", "2008-01-01"),
	})
	var ids []int64
	for _, one := range got {
		ids = append(ids, one.ID)
	}
	// A single and an album of one name are two releases; a live album is another recording.
	if want := []int64{3, 4, 6, 8, 13}; !slices.Equal(ids, want) {
		t.Errorf("lacking %v, want %v", ids, want)
	}
}

func catalogueFollowing(t *testing.T, catalogue *fakeCatalogue, source musicbrainz.Source) (music.Following, media.Follow, library.Desired, library.Identity) {
	t.Helper()
	following, opened := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music"})
	following.Catalogue = music.Catalogues{{Name: "deezer", Source: catalogue}}
	following.Exclusions = new(library.NewExclusions(opened))
	following.Releases = following.Discography.(musicbrainz.Provider)
	following.Logger = slog.New(slog.DiscardHandler)
	follow := media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artistWithID(t, opened, "artist-1"), CategoryID: 1}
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
			Entry: entry(11, "Tora", "album", "2010-05-05"), UPC: "500000000029", Artist: "Katupoken",
			Tracks: []deezer.Track{{Disc: 1, Position: 1, Title: "A", Seconds: 100}, {Disc: 1, Position: 2, Title: "B", Seconds: 100}},
		}},
	}
	return catalogue, &releasingSource{fakeDiscographySource: fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{{MBID: "rg-nebo", Title: "Nebo", PrimaryType: "Album", FirstReleaseDate: "2001-02-03"}}}}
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
	want := []library.CatalogueWork{{WorkID: added.WorkID, Title: "Tora", Type: "Album", Barcode: "500000000029", Year: 2010, Tracks: 2}}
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

	source.releases = []musicbrainz.Release{{MBID: "rel", Barcode: "500000000029", Media: []musicbrainz.Medium{{Tracks: make([]musicbrainz.Track, 7)}}}}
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
	group, release, err := music.Catalogue{Name: "deezer", Source: catalogue}.Album(t.Context(), "deezer:11")
	if err != nil || group.MBID != "deezer:11" || group.PrimaryType != "Album" || release.Barcode != "500000000029" ||
		len(release.Media) != 1 || len(release.Media[0].Tracks) != 2 || release.Media[0].Tracks[1].DurationMs != 100_000 {
		t.Errorf("Album = %+v %+v, %v", group, release, err)
	}
	for _, id := range []string{"deezer:404", "deezer:x"} {
		if _, _, err := (music.Catalogue{Name: "deezer", Source: catalogue}).Album(t.Context(), id); !errors.Is(err, musicbrainz.ErrNotFound) {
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

// holdTora runs a follow once so the Deezer release "Tora" of the given record type is held.
func holdTora(t *testing.T, kind string) (music.Following, media.Follow, *fakeCatalogue, *releasingSource) {
	t.Helper()
	catalogue, source := catalogueFixture()
	catalogue.albums[2][1] = entry(11, "Tora", kind, "2010-05-05")
	pressing := catalogue.pressings[11]
	pressing.Entry = catalogue.albums[2][1]
	catalogue.pressings[11] = pressing
	following, follow, _, _ := catalogueFollowing(t, catalogue, source)
	candidates, err := following.FollowCandidates(t.Context(), follow)
	if err != nil || len(candidates) != 2 {
		t.Fatalf("candidates = %v, %v", candidateIDs(candidates), err)
	}
	if err := following.AddFollowed(t.Context(), follow, candidates[0]); err != nil {
		t.Fatal(err)
	}
	return following, follow, catalogue, source
}

// later is a sweep after MusicBrainz changed: nothing cached.
func later(t *testing.T, following music.Following, source *releasingSource) music.Following {
	t.Helper()
	following.Discography = newProvider(t, source)
	following.Releases = following.Discography.(musicbrainz.Provider)
	return following
}

func TestFollowing_AHeldSingleDoesNotHoldBackTheAlbumOfItsName(t *testing.T) {
	following, follow, _, source := holdTora(t, "single")
	source.groups = append(source.groups, musicbrainz.ReleaseGroup{MBID: "rg-tora", Title: "Tora", PrimaryType: "Album"})
	// Even a barcode shared with the single must not join the album to it.
	source.releases = []musicbrainz.Release{{MBID: "rel", Barcode: "500000000029"}}

	candidates, err := later(t, following, source).FollowCandidates(t.Context(), follow)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"deezer:11", "rg-nebo", "rg-tora"}) || candidates[2].Held {
		t.Errorf("candidates = %+v, %v; want the album wanted", candidates, err)
	}
}

func TestFollowing_WithDeezerOffNothingIsAskedOfIt(t *testing.T) {
	following, follow, catalogue, source := holdTora(t, "album")
	following.Catalogue = music.Catalogues{{Name: "deezer", Source: catalogue, On: func() bool { return false }}}
	catalogue.calls = 0

	candidates, err := later(t, following, source).FollowCandidates(t.Context(), follow)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"rg-nebo"}) {
		t.Errorf("candidates = %v, %v", got, err)
	}
	if _, _, err := following.Catalogue.Album(t.Context(), "deezer:11"); !errors.Is(err, musicbrainz.ErrNotFound) {
		t.Errorf("album = %v, want not found", err)
	}
	if held, err := following.People.CatalogueWorksOfPerson(t.Context(), follow.SubjectID); err != nil || len(held) != 1 || catalogue.calls != 0 {
		t.Errorf("held %d, %v; Deezer asked %d times", len(held), err, catalogue.calls)
	}
}

func TestFollowing_TitlesStandInForTheTypesDeezerNamesNot(t *testing.T) {
	catalogue, source := catalogueFixture()
	catalogue.albums[2] = append(catalogue.albums[2],
		entry(12, "Vakor (Live)", "album", "2011-01-01"), entry(13, "Vakor Remixes", "ep", "2012-01-01"),
		entry(14, "Karaoke Vakor", "album", "2013-01-01"), entry(15, "Live and Let Vakor", "album", "2014-01-01"))
	following, follow, _, _ := catalogueFollowing(t, catalogue, source)

	for _, one := range []struct {
		filters string
		want    []string
	}{
		{"", []string{"deezer:15", "deezer:11", "rg-nebo"}},
		// The karaoke is another act's recording, whatever is left in.
		{`{"exclude_secondary_types":[]}`, []string{"deezer:15", "deezer:13", "deezer:12", "deezer:11", "rg-nebo"}},
		{`{"catalogue_releases":"exclude"}`, []string{"rg-nebo"}},
	} {
		follow.FiltersJSON = one.filters
		candidates, err := following.FollowCandidates(t.Context(), follow)
		if got := candidateIDs(candidates); err != nil || !slices.Equal(got, one.want) {
			t.Errorf("filters %q = %v, %v; want %v", one.filters, got, err, one.want)
		}
	}
}

func TestFollowing_ABarcodeMusicBrainzKnowsIsNotLacking(t *testing.T) {
	renamed := musicbrainz.ReleaseGroup{MBID: "rg-other", Title: "Another Spelling", PrimaryType: "Album"}
	for _, one := range []struct {
		name    string
		group   musicbrainz.ReleaseGroup
		broken  error
		exclude bool
		wanted  bool
	}{
		{name: "the release group is wanted instead", group: renamed, wanted: true},
		{name: "a release group the follow leaves out", group: musicbrainz.ReleaseGroup{MBID: "rg-other", PrimaryType: "Album", SecondaryTypes: []string{"Live"}}},
		{name: "one the user removed stays removed", group: renamed, exclude: true},
		{name: "a lookup that fails adds nothing", broken: errors.New("no answer")},
	} {
		t.Run(one.name, func(t *testing.T) {
			catalogue, source := catalogueFixture()
			// MusicBrainz prints the EAN, Deezer the UPC.
			source.barcodes = map[string][]musicbrainz.ReleaseGroupMatch{}
			if one.group.MBID != "" {
				source.barcodes["0500000000029"] = []musicbrainz.ReleaseGroupMatch{{ReleaseGroup: one.group}}
			}
			source.broken = one.broken
			following, follow, _, identity := catalogueFollowing(t, catalogue, source)
			if one.exclude {
				ids := []library.ExternalIDWrite{{Provider: music.ProviderReleaseGroup, ExternalID: "rg-other"}}
				if err := following.Exclusions.Exclude(t.Context(), clock.NewFakeAtEpoch().Now(), "music", "Another Spelling", ids); err != nil {
					t.Fatal(err)
				}
			}
			candidate := media.FollowCandidate{Provider: music.ProviderCatalogueAlbum, ExternalID: "deezer:11"}
			if err := following.AddFollowed(t.Context(), follow, candidate); (err != nil) != (one.broken != nil) {
				t.Fatal(err)
			}
			if held, err := following.People.CatalogueWorksOfPerson(t.Context(), follow.SubjectID); err != nil || len(held) != 0 {
				t.Errorf("catalogue works = %+v, %v", held, err)
			}
			_, wanted, err := identity.KnownWork(t.Context(), music.ProviderReleaseGroup, "rg-other")
			if err != nil || wanted != one.wanted {
				t.Errorf("release group wanted = %v, %v", wanted, err)
			}
			if _, noted, err := identity.KnownWork(t.Context(), music.ProviderCatalogueAlbum, "deezer:11"); err != nil || noted != one.wanted {
				t.Errorf("catalogue id noted = %v, %v", noted, err)
			}
		})
	}
}

func TestFollowing_ADiscographyThatMayBeCutOffLacksNothing(t *testing.T) {
	catalogue, source := catalogueFixture()
	for len(source.groups) < musicbrainz.DiscographyCap {
		source.groups = append(source.groups, musicbrainz.ReleaseGroup{MBID: "rg-" + strconv.Itoa(len(source.groups)), Title: "Nebo", PrimaryType: "Broadcast"})
	}
	following, follow, _, _ := catalogueFollowing(t, catalogue, source)
	candidates, err := following.FollowCandidates(t.Context(), follow)
	if err != nil || slices.Contains(candidateIDs(candidates), "deezer:11") || catalogue.calls != 0 {
		t.Errorf("err %v, Deezer asked %d times", err, catalogue.calls)
	}
}

func TestCatalogue_TheArtistIsTheOneNamesakeProvenBest(t *testing.T) {
	group := func(title, date string) musicbrainz.ReleaseGroup {
		return musicbrainz.ReleaseGroup{Title: title, FirstReleaseDate: date}
	}
	known := []musicbrainz.ReleaseGroup{
		group("Katupoken", "2004"), group("Greatest Hits", "2002"), group("Live", "2003"), group("Nebo", "2004"), group("Tora", "2006"), group("Vakor", "2008"),
	}
	of := func(titles ...string) []deezer.Entry {
		entries := make([]deezer.Entry, len(titles))
		for index, title := range titles {
			entries[index] = entry(int64(index), title, "album", "2004-01-01")
		}
		return entries
	}
	for _, one := range []struct {
		name          string
		known         []musicbrainz.ReleaseGroup
		first, second []deezer.Entry
		want          int
	}{
		{"the namesake sharing more wins", known, of("Nebo", "Tora"), of("Nebo", "Tora", "Vakor"), 3},
		{"a tie proves neither", known, of("Nebo", "Tora"), of("Tora", "Vakor"), 0},
		{"its own name and generic titles prove nothing", known, of("Katupoken", "Greatest Hits", "Live"), nil, 0},
		{"one shared title of many is not enough", known, of("Nebo"), nil, 0},
		{"one title of few, the same year", known[3:4], of("Nebo"), nil, 1},
		{"one title of few, years apart", []musicbrainz.ReleaseGroup{group("Nebo", "1990")}, of("Nebo"), nil, 0},
		{"a self-titled album alone", known[:1], of("Katupoken"), nil, 0},
	} {
		catalogue := &fakeCatalogue{
			artists: []deezer.ArtistHit{{ID: 1, Name: "Katupoken"}, {ID: 2, Name: "Katupoken"}},
			albums:  map[int64][]deezer.Entry{1: one.first, 2: one.second},
		}
		got, err := music.Catalogue{Name: "deezer", Source: catalogue}.Albums(t.Context(), "Katupoken", one.known)
		if err != nil || len(got) != one.want {
			t.Errorf("%s: %d entries, %v; want %d", one.name, len(got), err, one.want)
		}
	}
}

// plainSource lists discographies and cannot search a barcode.
type plainSource struct{ fakeDiscographySource }

func TestFollowing_WithNoSourceToAskABarcodeNothingIsAdded(t *testing.T) {
	catalogue, source := catalogueFixture()
	following, follow, _, identity := catalogueFollowing(t, catalogue, source)
	following.Releases = newProvider(t, &plainSource{})

	err := following.AddFollowed(t.Context(), follow, media.FollowCandidate{Provider: music.ProviderCatalogueAlbum, ExternalID: "deezer:11"})
	if !errors.Is(err, musicbrainz.ErrNoCapableSource) {
		t.Errorf("err = %v, want no capable source", err)
	}
	if _, found, err := identity.KnownWork(t.Context(), music.ProviderCatalogueAlbum, "deezer:11"); err != nil || found {
		t.Errorf("added without proof: %v, %v", found, err)
	}
}

func TestCatalogues_AReleaseTwoSourcesListIsOfferedOnce(t *testing.T) {
	known := []musicbrainz.ReleaseGroup{{Title: "Nebo", PrimaryType: "Album", FirstReleaseDate: "2001"}}
	artist := []deezer.ArtistHit{{ID: 1, Name: "Katupoken"}}
	first := &fakeCatalogue{artists: artist, albums: map[int64][]deezer.Entry{1: {
		entry(5, "Nebo", "album", "2001-03-01"), entry(6, "Vakor", "album", "2003-01-01"), entry(7, "Mel", "single", "2004-01-01"),
	}}}
	second := &fakeCatalogue{artists: artist, albums: map[int64][]deezer.Entry{1: {
		entry(50, "Nebo", "", "2001"),
		// The same album under an edition's name, its type unnamed.
		entry(60, "Vakor (Deluxe Edition)", "", "2003"),
		// An album of a single's name is another release.
		entry(70, "Mel", "album", "2005"),
		entry(80, "Zanuvode", "", "2007"),
	}}}
	sources := music.Catalogues{{Name: "deezer", Source: first}, {Name: "discogs", Source: second}}
	gaps, err := sources.Gaps(t.Context(), "Katupoken", known)
	var ids []string
	for _, group := range gaps {
		ids = append(ids, group.MBID)
	}
	if want := []string{"deezer:6", "deezer:7", "discogs:70", "discogs:80"}; err != nil || !slices.Equal(ids, want) {
		t.Errorf("gaps = %v, %v; want %v", ids, err, want)
	}
	// A list naming no type cannot tell a release from the single of its name.
	single := []musicbrainz.ReleaseGroup{{Title: "Zanuvode", PrimaryType: "Single", FirstReleaseDate: "2007"}}
	if got := music.Lacking(single, []deezer.Entry{entry(80, "Zanuvode", "", "2007")}); len(got) != 0 {
		t.Errorf("an unnamed type beside a single = %+v", got)
	}
	// One source failing leaves the other's answer.
	first.down = errors.New("down")
	gaps, err = sources.Gaps(t.Context(), "Katupoken", known)
	if err == nil || len(gaps) != 3 {
		t.Errorf("with one source down: %d releases, %v", len(gaps), err)
	}
}

// A second source never adds what is held under the first one's id, by title or by barcode, and reads its release's
// own type before adding.
func TestFollowing_ASecondSourceAddsNothingTheFirstAlreadyDid(t *testing.T) {
	catalogue, source := catalogueFixture()
	following, follow, _, identity := catalogueFollowing(t, catalogue, source)
	candidates, err := following.FollowCandidates(t.Context(), follow)
	if err != nil || len(candidates) != 2 {
		t.Fatalf("candidates = %v, %v", candidates, err)
	}
	if err := following.AddFollowed(t.Context(), follow, candidates[0]); err != nil {
		t.Fatal(err)
	}
	added, _, err := identity.KnownWork(t.Context(), music.ProviderCatalogueAlbum, "deezer:11")
	if err != nil {
		t.Fatal(err)
	}

	other := &fakeCatalogue{
		artists: []deezer.ArtistHit{{ID: 3, Name: "Katupoken"}},
		albums:  map[int64][]deezer.Entry{3: {entry(20, "Nebo", "", "2001"), entry(21, "Tora", "", "2010"), entry(22, "Tora Again", "", "2010")}},
		pressings: map[int64]deezer.Pressing{22: {
			Entry: entry(22, "Tora Again", "album", "2010"), UPC: "0500000000029", Artist: "Katupoken",
			Tracks: []deezer.Track{{Disc: 1, Position: 1, Title: "A"}},
		}},
	}
	following.Catalogue = append(following.Catalogue, music.Catalogue{Name: "discogs", Source: other})
	candidates, err = following.FollowCandidates(t.Context(), follow)
	got := candidateIDs(candidates)
	slices.Sort(got)
	if want := []string{"deezer:11", "discogs:22", "rg-nebo"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("with both sources = %v, %v; want %v", got, err, want)
	}
	// The first source switched off: the second still lists nothing held under the first one's id.
	following.Catalogue[0].On = func() bool { return false }
	alone, err := following.FollowCandidates(t.Context(), follow)
	got = candidateIDs(alone)
	slices.Sort(got)
	if want := []string{"discogs:22", "rg-nebo"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("the second source alone = %v, %v; want %v", got, err, want)
	}
	following.Catalogue[0].On = nil

	at := slices.IndexFunc(candidates, func(c media.FollowCandidate) bool { return c.ExternalID == "discogs:22" })
	if err := following.AddFollowed(t.Context(), follow, candidates[at]); err != nil {
		t.Fatal(err)
	}
	noted, found, err := identity.KnownWork(t.Context(), music.ProviderCatalogueAlbum, "discogs:22")
	if err != nil || !found || noted.WorkID != added.WorkID {
		t.Errorf("the same barcode = %+v, %v, %v; want work %d", noted, found, err, added.WorkID)
	}

	// Its page says single, which this follow leaves out.
	other.pressings[23] = deezer.Pressing{Entry: entry(23, "Short One", "single", "2012"), Artist: "Katupoken", Tracks: []deezer.Track{{Disc: 1, Position: 1, Title: "A"}}}
	follow.FiltersJSON = `{"include_primary_types":["Album"]}`
	if err := following.AddFollowed(t.Context(), follow, media.FollowCandidate{Provider: music.ProviderCatalogueAlbum, ExternalID: "discogs:23"}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := identity.KnownWork(t.Context(), music.ProviderCatalogueAlbum, "discogs:23"); err != nil || found {
		t.Errorf("a single was added: %v, %v", found, err)
	}
}
