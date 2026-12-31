package music_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/deezer"
	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

// fakeDiscographySource answers one canned discography per test.
type fakeDiscographySource struct {
	groups []musicbrainz.ReleaseGroup
	err    error
	calls  int
}

func (f *fakeDiscographySource) Name() string { return "fake" }
func (f *fakeDiscographySource) Album(context.Context, string, string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.New("not used")
}
func (f *fakeDiscographySource) ArtistReleaseGroups(context.Context, string) ([]musicbrainz.ReleaseGroup, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.groups, nil
}

// fixedCategory is CategoryFinder over one fixed category, standing in for
// the settings.Cache snapshot a real process asks fresh every run.
type fixedCategory settings.Category

func (f fixedCategory) CategoryForMediaType(mediaType string) (settings.Category, bool) {
	if mediaType != "music" {
		return settings.Category{}, false
	}
	return settings.Category(f), true
}

func (f fixedCategory) Category(id int64) (settings.Category, bool) {
	if id != f.ID {
		return settings.Category{}, false
	}
	return settings.Category(f), true
}

// newFollowing builds music's follow over a migrated library and a provider answering from source.
func newFollowing(t *testing.T, source musicbrainz.Source, categories music.CategoryFinder) (music.Following, *store.Store) {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	fake := clock.NewFakeAtEpoch()

	libraryStore, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open library: %v", err)
	}
	t.Cleanup(func() { _ = libraryStore.Close() })
	libraryOwner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations.Library: %v", err)
	}
	if err := store.Migrate(t.Context(), libraryStore, backups, libraryOwner); err != nil {
		t.Fatalf("Migrate library: %v", err)
	}

	metadataStore, err := storetest.Open(t, fake, store.Config{
		Name: "metadata", Path: filepath.Join(directory, "metadata.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open metadata: %v", err)
	}
	t.Cleanup(func() { _ = metadataStore.Close() })
	metadataOwner, err := migrations.Metadata()
	if err != nil {
		t.Fatalf("migrations.Metadata: %v", err)
	}
	if err := store.Migrate(t.Context(), metadataStore, backups, metadataOwner); err != nil {
		t.Fatalf("Migrate metadata: %v", err)
	}

	desired := library.NewDesired(libraryStore)
	provider := musicbrainz.New(musicbrainz.Config{
		Sources: []musicbrainz.Source{source}, Cache: metacache.New(metadataStore),
		Clock: fake, Logger: slog.New(slog.DiscardHandler),
	})
	return music.Following{
		People: library.NewPeople(libraryStore), Organisations: library.NewOrganisations(libraryStore), Identity: library.NewIdentity(libraryStore), Desired: &desired,
		Categories: categories, Discography: provider, Videos: provider, DefaultProfileID: 99, Clock: fake,
	}, libraryStore
}

// artistWithID creates a person with a MusicBrainz artist id.
func artistWithID(t *testing.T, opened *store.Store, artistMBID string) int64 {
	t.Helper()
	personID, err := library.NewPeople(opened).ResolvePerson(t.Context(), clock.NewFakeAtEpoch().Now(), library.PersonLink{
		Provider: music.ProviderArtist, ExternalID: artistMBID, Person: library.PersonIdentity{Name: "Katupoken"},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}
	return personID
}

func candidateIDs(candidates []media.FollowCandidate) []string {
	var ids []string
	for _, candidate := range candidates {
		ids = append(ids, candidate.ExternalID)
	}
	return ids
}

// The follow admits by its options, else the library's release types, newest first; live releases stay out.
func TestFollowing_AdmitsByTheOptionsElseTheLibrarysTypes(t *testing.T) {
	source := &fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{
		{MBID: "rg-old", Title: "First", PrimaryType: "Album", FirstReleaseDate: "1999"},
		{MBID: "rg-new", Title: "Latest", PrimaryType: "Album", FirstReleaseDate: "2021-05-01"},
		{MBID: "rg-ep", Title: "Short", PrimaryType: "EP", FirstReleaseDate: "2010"},
		{MBID: "rg-live", Title: "Live From a Tent", PrimaryType: "Album", SecondaryTypes: []string{"Live"}},
	}}
	following, opened := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music", MonitorReleaseTypes: []string{"Album"}})
	artist := artistWithID(t, opened, "katupoken-mbid")

	candidates, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artist, CategoryID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := candidateIDs(candidates); !slices.Equal(got, []string{"rg-new", "rg-old"}) {
		t.Errorf("by the library's types = %v, want the two albums, newest first", got)
	}
	candidates, err = following.FollowCandidates(t.Context(), media.Follow{
		SubjectType: "person", BackCatalogue: true, SubjectID: artist, CategoryID: 1, FiltersJSON: `{"include_primary_types":["EP"],"exclude_secondary_types":[]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := candidateIDs(candidates); !slices.Equal(got, []string{"rg-ep"}) {
		t.Errorf("by the follow's own types = %v, want the EP", got)
	}
}

// Adding makes a monitored album item in the follow's library; from then on the album is held, so a follow never
// brings back an album the user unmonitored (Invariant 71).
func TestFollowing_AddsIntoTheFollowsLibraryAndThenHoldsIt(t *testing.T) {
	source := &fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{{MBID: "rg-album", Title: "KI Pecezinu", PrimaryType: "Album"}}}
	categories := twoCategories{first: settings.Category{ID: 1, MediaType: "music"}, second: settings.Category{ID: 2, MediaType: "music"}}
	following, opened := newFollowing(t, source, categories)
	artist := artistWithID(t, opened, "katupoken-mbid")
	followed := media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artist, CategoryID: 2}

	candidates, err := following.FollowCandidates(t.Context(), followed)
	if err != nil || len(candidates) != 1 || candidates[0].Held {
		t.Fatalf("candidates = %+v, %v; want the album, not yet held", candidates, err)
	}
	if err := following.AddFollowed(t.Context(), followed, candidates[0]); err != nil {
		t.Fatal(err)
	}
	queries := librarydb.New(opened.Read())
	work, err := queries.GetWorkByExternalID(t.Context(), librarydb.GetWorkByExternalIDParams{Provider: "musicbrainz:release-group", ExternalID: "rg-album"})
	if err != nil {
		t.Fatal(err)
	}
	items, err := queries.ListDesiredItemsForWork(t.Context(), work.ID)
	if err != nil || len(items) != 1 || items[0].Monitored != 1 || items[0].CategoryID != 2 || items[0].ProfileID != 99 {
		t.Fatalf("items = %+v, %v; want one monitored album item in library 2 with the default profile", items, err)
	}
	candidates, err = following.FollowCandidates(t.Context(), followed)
	if err != nil || len(candidates) != 1 || !candidates[0].Held {
		t.Errorf("after adding, candidates = %+v, %v; want the album held", candidates, err)
	}
	candidates, err = following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artist, CategoryID: 1})
	if err != nil || len(candidates) != 1 || candidates[0].Held {
		t.Errorf("in the other library, candidates = %+v, %v; want the album, not held there", candidates, err)
	}
}

func TestFollowing_AnArtistWithoutAnIDCannotBeFollowedYet(t *testing.T) {
	following, opened := newFollowing(t, &fakeDiscographySource{}, fixedCategory{ID: 1, MediaType: "music"})
	person, err := library.NewPeople(opened).ResolveFolderArtist(t.Context(), clock.NewFakeAtEpoch().Now(), "local", "No Id Yet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: person, CategoryID: 1}); !errors.Is(err, media.ErrNoFollowSource) {
		t.Errorf("err = %v, want media.ErrNoFollowSource", err)
	}
}

func TestFollowing_VariousArtistsCannotBeFollowed(t *testing.T) {
	source := &fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{{MBID: "rg-1", Title: "Every Compilation", PrimaryType: "Album"}}}
	following, opened := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music"})
	person := artistWithID(t, opened, "89ad4ac3-39f7-470e-963a-56509c546377")
	_, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: person, CategoryID: 1})
	if !errors.Is(err, music.ErrNoDiscography) || source.calls != 0 {
		t.Errorf("err = %v after %d provider calls, want music.ErrNoDiscography and none", err, source.calls)
	}
}

type twoCategories struct{ first, second settings.Category }

func (c twoCategories) CategoryForMediaType(mediaType string) (settings.Category, bool) {
	if mediaType != "music" {
		return settings.Category{}, false
	}
	return c.first, true
}

func (c twoCategories) Category(id int64) (settings.Category, bool) {
	switch id {
	case c.first.ID:
		return c.first, true
	case c.second.ID:
		return c.second, true
	default:
		return settings.Category{}, false
	}
}

// labelSource answers a label's catalogue beside fakeDiscographySource's artist one.
type labelSource struct {
	fakeDiscographySource
	catalogue []musicbrainz.ReleaseGroup
}

func (l *labelSource) LabelReleaseGroups(context.Context, string) ([]musicbrainz.ReleaseGroup, error) {
	return l.catalogue, nil
}

// A label's follow adds what it releases from shortly before the follow on, or everything when asked.
func TestFollowing_ALabelBringsItsNewReleases(t *testing.T) {
	source := &labelSource{catalogue: []musicbrainz.ReleaseGroup{
		{MBID: "rg-old", Title: "Old", PrimaryType: "Album", FirstReleaseDate: "1999-01-01"},
		{MBID: "rg-new", Title: "New", PrimaryType: "Album", FirstReleaseDate: "2026-06-01"},
	}}
	following, opened := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music"})
	work, err := library.NewIdentity(opened).ResolveWorks(t.Context(), clock.NewFakeAtEpoch().Now(), []library.WorkLink{{
		Provider: music.ProviderReleaseGroup, ExternalID: "rg-held", Confidence: 1, Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Held", SortTitle: "held"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	label, _, err := library.NewOrganisations(opened).SetWorkOrganisation(t.Context(), time.Unix(0, 0), work[0], music.RoleLabel, "musicbrainz",
		&library.OrganisationLink{Kind: music.RoleLabel, Name: "Mute", Provider: music.ProviderLabel, ExternalID: "label-1"})
	if err != nil {
		t.Fatal(err)
	}
	followed := media.Follow{SubjectType: "organisation", SubjectID: label, CategoryID: 1, CreatedAt: time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC).Unix()}
	candidates, err := following.FollowCandidates(t.Context(), followed)
	if got := candidateIDs(candidates); err != nil || !slices.Equal(got, []string{"rg-new"}) || candidates[0].Role != "" {
		t.Errorf("new releases = %v (%+v), %v; want only the one from after the follow, with no artist role", got, candidates, err)
	}
	followed.BackCatalogue = true
	if candidates, _ := following.FollowCandidates(t.Context(), followed); !slices.Equal(candidateIDs(candidates), []string{"rg-new", "rg-old"}) {
		t.Errorf("back catalogue = %v; want both, newest first", candidateIDs(candidates))
	}
	if limit := following.FollowLimit(followed); limit != 200 {
		t.Errorf("a label's limit = %d, want 200 a run", limit)
	}
}

// Without its older albums an artist's follow takes what comes out from shortly before it on: albums, those only Deezer or
// Lidarr lists, and videos; one without a date is not known to be new.
func TestFollowing_AnArtistWithoutTheBackCatalogueBringsOnlyNewReleases(t *testing.T) {
	source := &fakeVideoSource{
		fakeDiscographySource: fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{
			{MBID: "rg-old", Title: "Old", PrimaryType: "Album", FirstReleaseDate: "2001-02-03"},
			{MBID: "rg-new", Title: "New", PrimaryType: "Album", FirstReleaseDate: "2026-06-01"},
			{MBID: "rg-undated", Title: "Undated", PrimaryType: "Album"},
		}},
		catalogue: musicbrainz.VideoCatalogue{
			Recordings: []musicbrainz.RecordingMatch{
				{RecordingMBID: "rec-old", Title: "Old Song", ReleaseGroups: []musicbrainz.ReleaseGroup{{MBID: "rg-old", FirstReleaseDate: "2001-02-03"}}},
				{RecordingMBID: "rec-new", Title: "New Song", ReleaseGroups: []musicbrainz.ReleaseGroup{{MBID: "rg-new", FirstReleaseDate: "2026-06-01"}}},
				{RecordingMBID: "rec-loose", Title: "Loose Song"},
			},
			Concerts: []musicbrainz.ReleaseGroup{{MBID: "live-old", Title: "Old Night", FirstReleaseDate: "2002"}, {MBID: "live-new", Title: "New Night", FirstReleaseDate: "2026-07"}},
		},
	}
	following, opened := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music", MusicVideos: true})
	following.Listed = func(context.Context, int64, string) ([]arrimport.LidarrAlbum, error) {
		return []arrimport.LidarrAlbum{{ForeignAlbumID: "listed-old", Title: "A", ReleaseDate: "2004-03-02T00:00:00Z"}, {ForeignAlbumID: "listed-new", Title: "B", ReleaseDate: "2026-08-02T00:00:00Z"}}, nil
	}
	following.Catalogue = music.Catalogues{{Name: "deezer", Source: &fakeCatalogue{
		artists: []deezer.ArtistHit{{ID: 2, Name: "Katupoken"}},
		albums:  map[int64][]deezer.Entry{2: {entry(10, "Old", "album", "2001-02-03"), entry(13, "New", "album", "2026-06-01"), entry(11, "Tora", "album", "2010-05-05"), entry(12, "Mira", "album", "2026-09-01")}},
	}}}
	following.Exclusions = new(library.NewExclusions(opened))
	following.Releases = following.Discography.(musicbrainz.Provider)
	following.Logger = slog.New(slog.DiscardHandler)
	follow := media.Follow{SubjectType: "person", SubjectID: artistWithID(t, opened, "artist-1"), CategoryID: 1, CreatedAt: time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC).Unix()}

	for back, want := range map[bool][]string{
		false: {"deezer:12", "listed-new", "live-new", "rec-new", "rg-new"},
		true: {"deezer:11", "deezer:12", "listed-new", "listed-old", "live-new", "live-old", "rec-loose", "rec-new", "rec-old",
			"rg-new", "rg-old", "rg-undated"},
	} {
		follow.BackCatalogue = back
		candidates, err := following.FollowCandidates(t.Context(), follow)
		got := candidateIDs(candidates)
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("back catalogue %v = %v, %v; want %v", back, got, err, want)
		}
	}
}

// fakeVideoSource is a discography source that also lists one artist's videos.
type fakeVideoSource struct {
	fakeDiscographySource
	catalogue musicbrainz.VideoCatalogue
}

func (f *fakeVideoSource) ArtistVideos(context.Context, string) (musicbrainz.VideoCatalogue, error) {
	return f.catalogue, nil
}

// With the library's switch on, the artist's video recordings and live video groups are candidates beside the albums;
// adding one makes a credited, monitored one-file video work, and the library holds it afterwards. Off: no video at all.
func TestFollowing_VideosAreWantedOnlyWhereTheLibrarySwitchedThemOn(t *testing.T) {
	source := &fakeVideoSource{
		fakeDiscographySource: fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{{MBID: "rg-album", Title: "Invented Album", PrimaryType: "Album"}}},
		catalogue: musicbrainz.VideoCatalogue{
			Recordings: []musicbrainz.RecordingMatch{{
				RecordingMBID: "rec-1", Title: "Invented Song",
				ReleaseGroups: []musicbrainz.ReleaseGroup{{MBID: "rg-album", FirstReleaseDate: "2018-04-01"}},
			}},
			Concerts: []musicbrainz.ReleaseGroup{{MBID: "rg-live", Title: "Invented Live", FirstReleaseDate: "2020-06-01", SecondaryTypes: []string{"Live"}}},
		},
	}
	off := settings.Category{ID: 1, MediaType: "music", Kind: "general"}
	on := settings.Category{ID: 2, MediaType: "music", Kind: "general", MusicVideos: true}
	following, opened := newFollowing(t, source, twoCategories{first: off, second: on})
	following.VideoProfile = func(settings.Category) int64 { return 77 }
	artist := artistWithID(t, opened, "katupoken-mbid")

	candidates, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artist, CategoryID: 1})
	if err != nil || !slices.Equal(candidateIDs(candidates), []string{"rg-album"}) {
		t.Fatalf("switch off: candidates = %v, %v; want the album only", candidateIDs(candidates), err)
	}
	followed := media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artist, CategoryID: 2}
	candidates, err = following.FollowCandidates(t.Context(), followed)
	if err != nil {
		t.Fatal(err)
	}
	want := []media.FollowCandidate{
		{Provider: music.ProviderReleaseGroup, ExternalID: "rg-album", Title: "Invented Album", Role: music.CreditRoleArtist},
		{Provider: music.ProviderLiveVideo, ExternalID: "rg-live", Title: "Invented Live", Year: 2020, Role: music.CreditRoleArtist},
		{Provider: music.ProviderVideoRecording, ExternalID: "rec-1", Title: "Invented Song", Year: 2018, Role: music.CreditRoleArtist,
			Also: map[string]string{music.ProviderVideoAlbum: "rg-album/rec-1"}},
	}
	if !reflect.DeepEqual(candidates, want) {
		t.Fatalf("switch on: candidates = %+v, want %+v", candidates, want)
	}
	for _, candidate := range candidates[1:] {
		if err := following.AddFollowed(t.Context(), followed, candidate); err != nil {
			t.Fatal(err)
		}
	}
	queries := librarydb.New(opened.Read())
	concert, err := queries.GetWorkByExternalID(t.Context(), librarydb.GetWorkByExternalIDParams{Provider: music.ProviderLiveVideo, ExternalID: "rg-live"})
	if err != nil || concert.Subtype.String != music.SubtypeConcertVideo {
		t.Fatalf("concert work = %+v, %v; want subtype %q", concert, err, music.SubtypeConcertVideo)
	}
	items, err := queries.ListDesiredItemsForWork(t.Context(), concert.ID)
	if err != nil || len(items) != 1 || items[0].Monitored != 1 || items[0].CategoryID != 2 || items[0].RequiredCount.Int64 != 1 {
		t.Fatalf("concert items = %+v, %v; want one monitored item for one file in library 2", items, err)
	}
	if profile, _, err := library.NewDesired(opened).Overrides(t.Context(), items[0].ID); err != nil || profile != 77 || items[0].ProfileID != 77 {
		t.Errorf("concert profile = %d (item %d), %v; want the video profile 77 chosen for the item", profile, items[0].ProfileID, err)
	}
	albumVideo, err := queries.GetWorkByExternalID(t.Context(), librarydb.GetWorkByExternalIDParams{Provider: music.ProviderVideoAlbum, ExternalID: "rg-album/rec-1"})
	if err != nil || albumVideo.Subtype.String != music.SubtypeMusicVideo {
		t.Fatalf("music video work by its album id = %+v, %v; want subtype %q", albumVideo, err, music.SubtypeMusicVideo)
	}
	again, err := following.FollowCandidates(t.Context(), followed)
	if err != nil || len(again) != 3 || again[1].Held != true || again[2].Held != true || again[0].Held {
		t.Errorf("after adding, candidates = %+v, %v; want both videos held and the album not", again, err)
	}
}

// An album a connected Lidarr lists is brought in past the release-type filter, also when MusicBrainz's list lacks it.
func TestFollowing_AnAlbumLidarrListsIsAdmittedWhateverTheFilterSays(t *testing.T) {
	source := &fakeDiscographySource{groups: []musicbrainz.ReleaseGroup{
		{MBID: "rg-album", Title: "First", PrimaryType: "Album", FirstReleaseDate: "1999"},
		{MBID: "rg-live", Title: "Live From a Tent", PrimaryType: "Album", SecondaryTypes: []string{"Live"}},
		{MBID: "rg-other-live", Title: "Another Tent", PrimaryType: "Album", SecondaryTypes: []string{"Live"}},
	}}
	following, opened := newFollowing(t, source, fixedCategory{ID: 1, MediaType: "music", MonitorReleaseTypes: []string{"Album"}})
	following.Listed = func(_ context.Context, categoryID int64, artistMBID string) ([]arrimport.LidarrAlbum, error) {
		if categoryID != 1 || artistMBID != "katupoken-mbid" {
			t.Errorf("asked for category %d artist %q", categoryID, artistMBID)
		}
		return []arrimport.LidarrAlbum{
			{ForeignAlbumID: "rg-live", Title: "Live From a Tent"},
			{ForeignAlbumID: "rg-unknown", Title: "Only Lidarr Has It", ReleaseDate: "2004-03-02T00:00:00Z"},
		}, nil
	}
	artist := artistWithID(t, opened, "katupoken-mbid")

	candidates, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artist, CategoryID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := candidateIDs(candidates); !slices.Equal(got, []string{"rg-unknown", "rg-album", "rg-live"}) {
		t.Errorf("candidates = %v, want the album plus the two Lidarr lists, newest first; the unlisted live release stays out", got)
	}
	if candidates[0].Year != 2004 {
		t.Errorf("year of the Lidarr-only album = %d, want 2004", candidates[0].Year)
	}
}

func (twoCategories) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }

func (fixedCategory) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }

// statusSource lists bootleg-only groups only when asked, and answers each status's groups.
type statusSource struct {
	fakeDiscographySource
}

func (s *statusSource) ArtistReleaseGroups(ctx context.Context, _ string) ([]musicbrainz.ReleaseGroup, error) {
	groups := []musicbrainz.ReleaseGroup{{MBID: "rg-official", Title: "Nebo", PrimaryType: "Album"}}
	if musicbrainz.IncludesBootlegOnlyGroups(ctx) {
		groups = append(groups, musicbrainz.ReleaseGroup{MBID: "rg-bootleg", Title: "Nebo Live Tape", PrimaryType: "Album"},
			musicbrainz.ReleaseGroup{MBID: "rg-promo", Title: "Nebo Sampler", PrimaryType: "Album"})
	}
	return groups, nil
}

func (s *statusSource) ArtistReleaseGroupsByStatus(_ context.Context, _, status string) ([]musicbrainz.ReleaseGroup, error) {
	return []musicbrainz.ReleaseGroup{{MBID: "rg-" + map[string]string{"promotion": "promo", "bootleg": "bootleg"}[status], PrimaryType: "Album"}}, nil
}

func TestFollowing_ReleaseStatusIsOfficialUnlessTheFollowOrTheLibrarySaysOtherwise(t *testing.T) {
	for name, test := range map[string]struct {
		bootlegLibrary bool
		filters        string
		want           []string
	}{
		"a group with only a bootleg is not wanted": {want: []string{"rg-official"}},
		"a library listing bootleg-only releases":   {bootlegLibrary: true, want: []string{"rg-official", "rg-bootleg", "rg-promo"}},
		"the follow's own choice beats the library": {bootlegLibrary: true, filters: `{"release_statuses":["official"]}`, want: []string{"rg-official"}},
		"official and promotion":                    {filters: `{"release_statuses":["official","promotion"]}`, want: []string{"rg-official", "rg-promo"}},
		"bootlegs alone":                            {filters: `{"release_statuses":["bootleg"]}`, want: []string{"rg-bootleg"}},
	} {
		t.Run(name, func(t *testing.T) {
			following, opened := newFollowing(t, &statusSource{}, fixedCategory{ID: 1, MediaType: "music", IncludeBootlegOnly: test.bootlegLibrary})
			follow := media.Follow{SubjectType: "person", BackCatalogue: true, SubjectID: artistWithID(t, opened, "artist-1"), CategoryID: 1, FiltersJSON: test.filters}
			candidates, err := following.FollowCandidates(t.Context(), follow)
			if got := candidateIDs(candidates); err != nil || !slices.Equal(got, test.want) {
				t.Errorf("admitted %v, %v; want %v", got, err, test.want)
			}
		})
	}
}
