package music_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// fakeTrackLookup answers recording searches by "artist/title" and lookups by id.
type fakeTrackLookup struct {
	searches   map[string][]musicbrainz.RecordingMatch
	recordings map[string]musicbrainz.RecordingMatch
	// searchErr makes every search fail, as an outage does.
	searchErr error
}

func (f fakeTrackLookup) SearchRecordings(_ context.Context, _ musicbrainz.Priority, artist, title string, _ int) ([]musicbrainz.RecordingMatch, error) {
	return f.searches[artist+"/"+title], f.searchErr
}

func (f fakeTrackLookup) Recording(_ context.Context, _ musicbrainz.Priority, mbid string) (musicbrainz.RecordingMatch, error) {
	if recording, found := f.recordings[mbid]; found {
		return recording, nil
	}
	return musicbrainz.RecordingMatch{}, musicbrainz.ErrNotFound
}

func newTrackConsumer(t *testing.T, albums music.AlbumLookup, search music.Searcher, tracks music.TrackLookup) (music.Consumer, *store.Store, *fsx.Mem) {
	t.Helper()
	opened, fsys, fake := newTestLibrary(t)
	attempts := library.NewAttempts(opened)
	consumer := music.NewConsumer(music.ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened),
		Unidentified: library.NewUnidentified(opened), Attempts: &attempts,
		Matcher: music.NewMatcher(music.MatcherConfig{Albums: albums, Search: search, Tracks: tracks}),
		Clock:   fake, Logger: slog.New(slog.DiscardHandler),
	})
	return consumer, opened, fsys
}

func untaggedTrack(t *testing.T, fsys *fsx.Mem, relPath, artist, album, title string, seconds int) scan.Observed {
	t.Helper()
	content := []byte("untagged " + relPath)
	writeMusicFile(t, fsys, relPath, content)
	observed := observedFile(relPath, int64(len(content)), mediatool.Tags{"title": title, "artist": artist, "album": album})
	observed.Probe.Measured.Duration = time.Duration(seconds) * time.Second
	return observed
}

// releaseGroupOf answers which release group a file was identified as, "" when none.
func releaseGroupOf(t *testing.T, opened *store.Store, relPath string) string {
	t.Helper()
	var mbid string
	err := opened.Read().QueryRowContext(t.Context(), `SELECT e.external_id FROM library_path lp
		JOIN work_file f ON f.media_object_id = lp.media_object_id
		JOIN work_external_id e ON e.work_id = f.work_id AND e.provider = ?
		WHERE lp.rel_path = ?`, music.ProviderReleaseGroup, relPath).Scan(&mbid)
	if err != nil {
		return ""
	}
	return mbid
}

func recordingOn(mbid, title string, seconds int, groups ...musicbrainz.ReleaseGroup) musicbrainz.RecordingMatch {
	return musicbrainz.RecordingMatch{RecordingMBID: mbid, Title: title, ArtistCredit: "Lefite", DurationMs: int64(seconds) * 1000, ReleaseGroups: groups}
}

var (
	rgTrue       = musicbrainz.ReleaseGroup{MBID: "rg-true", Title: "True", PrimaryType: "Album", FirstReleaseDate: "2013-09-13"}
	rgWakeSingle = musicbrainz.ReleaseGroup{MBID: "rg-wake-single", Title: "Budo Me Up", PrimaryType: "Single", FirstReleaseDate: "2013-06-17"}
	rgBravo      = musicbrainz.ReleaseGroup{MBID: "rg-bravo", Title: "Bravo Hits 82", PrimaryType: "Album", SecondaryTypes: []string{"Compilation"}, FirstReleaseDate: "2013-08-01"}
	// rgClubClassics is a Various Artists album MusicBrainz never marked a compilation, dated first.
	rgClubClassics = musicbrainz.ReleaseGroup{MBID: "rg-club-classics", Title: "Club Classics", PrimaryType: "Album", FirstReleaseDate: "2013-01-01",
		ArtistCredit: []musicbrainz.ArtistCredit{{MBID: "89ad4ac3-39f7-470e-963a-56509c546377", Name: "Various Artists", ArtistName: "Various Artists"}}}
	rgStories     = musicbrainz.ReleaseGroup{MBID: "rg-stories", Title: "Stories", PrimaryType: "Album", FirstReleaseDate: "2015-10-02"}
	rgLevels      = musicbrainz.ReleaseGroup{MBID: "rg-levels", Title: "Levels", PrimaryType: "Single", FirstReleaseDate: "2011-10-28"}
	rgForever     = musicbrainz.ReleaseGroup{MBID: "rg-forever", Title: "Lefite Bacizil", PrimaryType: "Album", SecondaryTypes: []string{"Compilation"}, FirstReleaseDate: "2020"}
	rgEssentials  = musicbrainz.ReleaseGroup{MBID: "rg-essentials", Title: "Essentials", PrimaryType: "Album", SecondaryTypes: []string{"Compilation"}, FirstReleaseDate: "2018"}
	rgLookingGlas = musicbrainz.ReleaseGroup{MBID: "rg-looking-glass", Title: "Besag Gekulup the Bemokav Rifal", PrimaryType: "Album", SecondaryTypes: []string{"Soundtrack"}, FirstReleaseDate: "2016-05-27"}
)

// A playlist is no album: each of its tracks goes to the album its recording comes from, the
// studio album before the single before a compilation ("Essentials", the main library).
func TestObserve_APlaylistFolderIsIdentifiedTrackByTrack(t *testing.T) {
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"Lefite/Budo Me Up":  {recordingOn("rec-wake", "Budo Me Up", 247, rgWakeSingle, rgBravo, rgClubClassics, rgTrue)},
		"Lefite/Levels":      {recordingOn("rec-levels", "Levels", 200, rgForever, rgLevels)},
		"Lefite/Caz Gotabam": {recordingOn("rec-brother", "Caz Gotabam", 255, rgStories, rgTrue)},
	}}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	batch := []scan.Observed{
		untaggedTrack(t, fsys, "Lefite/Playlist (2018)/01.m4a", "Lefite", "Playlist", "Budo Me Up", 248),
		untaggedTrack(t, fsys, "Lefite/Playlist (2018)/02.m4a", "Lefite", "Playlist", "Levels", 201),
		untaggedTrack(t, fsys, "Lefite/Playlist (2018)/03.m4a", "Lefite", "Playlist", "Caz Gotabam", 255),
	}

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	for relPath, want := range map[string]string{
		"Lefite/Playlist (2018)/01.m4a": "rg-true", "Lefite/Playlist (2018)/02.m4a": "rg-levels", "Lefite/Playlist (2018)/03.m4a": "rg-true",
	} {
		if got := releaseGroupOf(t, opened, relPath); got != want {
			t.Errorf("%s identified as %q, want %q", relPath, got, want)
		}
	}
}

// The folder is a hint: a recording that is on the album the folder names goes there, even a compilation.
func TestObserve_ATrackGoesToTheAlbumItsFolderNamesWhenItIsOnIt(t *testing.T) {
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"Lefite/Budo Me Up": {recordingOn("rec-wake", "Budo Me Up", 247, rgTrue, rgEssentials)},
	}}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	batch := []scan.Observed{untaggedTrack(t, fsys, "Lefite/Essentials (2018)/01.m4a", "Lefite", "Essentials", "Budo Me Up", 247)}

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, "Lefite/Essentials (2018)/01.m4a"); got != "rg-essentials" {
		t.Errorf("identified as %q, want the folder's own album rg-essentials", got)
	}
}

// A file sorted into the wrong album folder goes to the album its recording is on, when its own
// fingerprint or embedded id names that recording (Lidarr misfiles, the main library).
func TestObserve_AMisfiledTrackGoesToItsOwnAlbumNotItsFolders(t *testing.T) {
	fire := "0a1b2c3d-0000-4000-8000-000000000003"
	tracks := fakeTrackLookup{recordings: map[string]musicbrainz.RecordingMatch{
		fire: {RecordingMBID: fire, Title: "Just Like Tepa", ArtistCredit: "P!po", DurationMs: 215000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgLookingGlas}},
	}}
	// Its tags still name the folder's album, which a title search alone would answer.
	search := &fakeSearcher{matches: []musicbrainz.ReleaseGroupMatch{
		{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: releaseGroupMBID, Title: "Kebilegev Bibihi"}, ArtistCredit: "P!po"},
	}}
	consumer, opened, fsys := newTrackConsumer(t, traumaLookup(releaseGroupMBID), search, tracks)
	misfiled := "P!po/Kebilegev Bibihi (2017)/P!po - 07 - Just Like Tepa.m4a"
	file := untaggedTrack(t, fsys, misfiled, "P!po", "Kebilegev Bibihi", "Just Like Tepa", 215)
	file.Probe.Tags["musicbrainz_trackid"] = fire
	batch := append(untaggedTraumaBatch(t, fsys), file)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, "P!po/Kebilegev Bibihi (2017)/P!po - 01 - Kebilegev Bibihi.m4a"); got != releaseGroupMBID {
		t.Fatalf("the album's own files went to %q, want %q", got, releaseGroupMBID)
	}
	if got := releaseGroupOf(t, opened, misfiled); got != "rg-looking-glass" {
		t.Errorf("misfiled track identified as %q, want the album its recording is on", got)
	}
}

// A title search alone does not take a file from the album its folder's files agree on: Dafof
// Natuser recorded one standard many times (the main library, 2026-09-28).
func TestObserve_ASearchedTakeElsewhereDoesNotOutweighAgreeingSiblings(t *testing.T) {
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"P!po/Just Like Tepa": {{RecordingMBID: "rec-fire", Title: "Just Like Tepa", ArtistCredit: "P!po", DurationMs: 215000,
			ReleaseGroups: []musicbrainz.ReleaseGroup{rgLookingGlas}}},
	}}
	consumer, opened, fsys := newTrackConsumer(t, traumaLookup(releaseGroupMBID), nil, tracks)
	relPath := "P!po/Kebilegev Bibihi (2017)/P!po - 07 - Just Like Tepa.m4a"
	batch := append(untaggedTraumaBatch(t, fsys), untaggedTrack(t, fsys, relPath, "P!po", "Kebilegev Bibihi", "Just Like Tepa", 215))

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != releaseGroupMBID {
		t.Errorf("identified as %q, want the siblings' album %q", got, releaseGroupMBID)
	}
}

// A track the matched edition lacks is still on the folder's album when another of its editions
// carries the recording: "You Fic Do Heguz" on Gulofip's "The Kalezane Greatest Hits".
func TestObserve_ATrackOnAnotherEditionStaysOnTheFoldersAlbum(t *testing.T) {
	bonus := "0a1b2c3d-0000-4000-8000-000000000004"
	trauma := musicbrainz.ReleaseGroup{MBID: releaseGroupMBID, Title: "Kebilegev Bibihi", PrimaryType: "Album", FirstReleaseDate: "2017-10-13"}
	single := musicbrainz.ReleaseGroup{MBID: "rg-single", Title: "Secrets", PrimaryType: "Single", FirstReleaseDate: "2017-01-01"}
	tracks := fakeTrackLookup{recordings: map[string]musicbrainz.RecordingMatch{
		bonus: {RecordingMBID: bonus, Title: "Secrets", ArtistCredit: "P!po", DurationMs: 220000, ReleaseGroups: []musicbrainz.ReleaseGroup{single, trauma}},
	}}
	consumer, opened, fsys := newTrackConsumer(t, traumaLookup(releaseGroupMBID), nil, tracks)
	relPath := "P!po/Kebilegev Bibihi (2017)/P!po - 13 - Secrets.m4a"
	file := untaggedTrack(t, fsys, relPath, "P!po", "Kebilegev Bibihi", "Secrets", 220)
	file.Probe.Tags["musicbrainz_trackid"] = bonus
	batch := append(untaggedTraumaBatch(t, fsys), file)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != releaseGroupMBID {
		t.Errorf("identified as %q, want the folder's album %q", got, releaseGroupMBID)
	}
}

// A recording id naming a song of another title is a wrong link: the file is found by its own title.
func TestObserve_ARecordingOfAnotherTitleIsNotTheFile(t *testing.T) {
	wrong := "0a1b2c3d-0000-4000-8000-000000000001"
	rgPoints := musicbrainz.ReleaseGroup{MBID: "rg-hybrid", Title: "Nafazo Nohugu", PrimaryType: "Album", FirstReleaseDate: "2000-10-24"}
	rgMidnight := musicbrainz.ReleaseGroup{MBID: "rg-midnight", Title: "Gasofum to Nodokiru", PrimaryType: "Album", FirstReleaseDate: "2007-05-14"}
	tracks := fakeTrackLookup{
		recordings: map[string]musicbrainz.RecordingMatch{
			wrong: {RecordingMBID: wrong, Title: "Zacami of Lupidegep", ArtistCredit: "Zovoda Zita", DurationMs: 209000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgPoints}},
		},
		searches: map[string][]musicbrainz.RecordingMatch{
			"Zovoda Zita/Tusa I'fi Zoke": {{RecordingMBID: "rec-done", Title: "Tusa I'fi Zoke", ArtistCredit: "Zovoda Zita", DurationMs: 205000,
				ReleaseGroups: []musicbrainz.ReleaseGroup{rgMidnight}}},
		},
	}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	file := untaggedTrack(t, fsys, "Zovoda Zita/Essentials (2020)/11.m4a", "Zovoda Zita", "Essentials", "Tusa I'fi Zoke", 205)
	file.Probe.Tags["musicbrainz_trackid"] = wrong

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{file}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, "Zovoda Zita/Essentials (2020)/11.m4a"); got != "rg-midnight" {
		t.Errorf("identified as %q, want rg-midnight by its own title", got)
	}
}

// A qualified title is still the song: "Buvezun (zasukugo version)" is found as "Buvezun".
func TestObserve_AQualifiedTitleFindsItsSong(t *testing.T) {
	rgBrothers := musicbrainz.ReleaseGroup{MBID: "rg-brothers", Title: "Feferipu and Rividuf", PrimaryType: "Album", FirstReleaseDate: "1973-08-01"}
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"The Mesacu Feferipu Huse/Buvezun": {{RecordingMBID: "rec-jessica", Title: "Buvezun", ArtistCredit: "The Mesacu Feferipu Huse",
			DurationMs: 452000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgBrothers}}},
	}}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	relPath := "The Mesacu Feferipu Huse/Essentials (1)/02.m4a"
	file := untaggedTrack(t, fsys, relPath, "The Mesacu Feferipu Huse", "Essentials", "Buvezun (zasukugo version)", 452)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{file}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != "rg-brothers" {
		t.Errorf("identified as %q, want rg-brothers", got)
	}
}

// The search carries the title without its qualifiers and the first credited artist, since MusicBrainz holds neither.
func TestObserve_ARemasterTagAndAJoinedArtistAreSearchedBySongAndFirstArtist(t *testing.T) {
	rgOwn := musicbrainz.ReleaseGroup{MBID: "rg-own", Title: "Invented Record", PrimaryType: "Album", FirstReleaseDate: "2011-01-01"}
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"Lefite/Invented Song": {{RecordingMBID: "rec-own", Title: "Invented Song", ArtistCredit: "Lefite", DurationMs: 201000,
			ReleaseGroups: []musicbrainz.ReleaseGroup{rgOwn}}},
	}}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	relPath := "Lefite/Loose/01.m4a"
	file := untaggedTrack(t, fsys, relPath, "Lefite feat. Guest Name", "Loose", "Invented Song (2011 Remaster)", 201)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{file}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != "rg-own" {
		t.Errorf("identified as %q, want rg-own", got)
	}
}

// An outage is not an answer: a file whose album or track lookup failed is tried again, not left as having no match.
func TestObserve_AFailedLookupIsRetriedNotFinal(t *testing.T) {
	down := errors.New("provider down")
	t.Run("track", func(t *testing.T) { observeRetried(t, &fakeAlbumLookup{}, fakeTrackLookup{searchErr: down}) })
	t.Run("album", func(t *testing.T) { observeRetried(t, &fakeAlbumLookup{err: down}, fakeTrackLookup{}) })
}

func observeRetried(t *testing.T, albums *fakeAlbumLookup, tracks fakeTrackLookup) {
	t.Helper()
	consumer, opened, fsys := newTrackConsumer(t, albums, nil, tracks)
	relPath := "Lefite/Loose/01.m4a"
	file := untaggedTrack(t, fsys, relPath, "Lefite", "Loose", "Invented Song", 201)
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{file}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	size := int64(len("untagged " + relPath))
	registered, err := library.NewPhysical(opened).RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: relPath, SizeBytes: size, QuickHash: mustQuickHash(t, fsys, relPath, size), FirstSeenAt: observedAt},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	attempts, err := library.NewAttempts(opened).List(t.Context(), registered[0].MediaObjectID)
	if err != nil || len(attempts) != 1 || attempts[0].Outcome != library.AttemptRetry {
		t.Errorf("attempts = %+v, %v; want one retry", attempts, err)
	}
}

// Of two otherwise equal albums, the one holding the recording titled exactly as the file wins:
// "Masosa All the Sece" is not its instrumental (the main library, 2026-09-27).
func TestObserve_TheExactlyTitledRecordingBeatsItsInstrumental(t *testing.T) {
	rgParty := musicbrainz.ReleaseGroup{MBID: "rg-party", Title: "The Togadok Mazar", PrimaryType: "Album", FirstReleaseDate: "2014-06-13"}
	rgInstrumentals := musicbrainz.ReleaseGroup{MBID: "rg-instrumentals", Title: "The Togadok Mazar: Acapellas + Instrumentals", PrimaryType: "Album", FirstReleaseDate: "2014-06-01"}
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"Zovoda Zita/Masosa All the Sece": {
			{RecordingMBID: "rec-instrumental", Title: "Masosa All the Sece (instrumental)", ArtistCredit: "Zovoda Zita", DurationMs: 355000,
				ReleaseGroups: []musicbrainz.ReleaseGroup{rgInstrumentals}},
			{RecordingMBID: "rec-guilty", Title: "Masosa All the Sece", ArtistCredit: "Zovoda Zita", DurationMs: 355000,
				ReleaseGroups: []musicbrainz.ReleaseGroup{rgParty}},
		},
	}}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	relPath := "Zovoda Zita/Essentials (2020)/20.m4a"
	file := untaggedTrack(t, fsys, relPath, "Zovoda Zita", "Essentials", "Masosa All the Sece", 355)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{file}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != "rg-party" {
		t.Errorf("identified as %q, want rg-party", got)
	}
}

// Named only as its instrumental, a sung file is still found as the song by its exact title.
func TestObserve_AFileNamedOnlyAsItsInstrumentalIsSearchedForTheSong(t *testing.T) {
	instrumental := "0a1b2c3d-0000-4000-8000-000000000002"
	rgParty := musicbrainz.ReleaseGroup{MBID: "rg-party", Title: "The Togadok Mazar", PrimaryType: "Album", FirstReleaseDate: "2014-06-13"}
	rgInstrumentals := musicbrainz.ReleaseGroup{MBID: "rg-instrumentals", Title: "The Togadok Mazar: Acapellas + Instrumentals", PrimaryType: "Album", FirstReleaseDate: "2014-06-01"}
	tracks := fakeTrackLookup{
		recordings: map[string]musicbrainz.RecordingMatch{instrumental: {RecordingMBID: instrumental, Title: "Masosa All the Sece (instrumental)",
			ArtistCredit: "Zovoda Zita", DurationMs: 355000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgInstrumentals}}},
		searches: map[string][]musicbrainz.RecordingMatch{"Zovoda Zita/Masosa All the Sece": {{RecordingMBID: "rec-guilty", Title: "Masosa All the Sece",
			ArtistCredit: "Zovoda Zita", DurationMs: 355000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgParty}}}},
	}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	relPath := "Zovoda Zita/Essentials (2020)/20.m4a"
	file := untaggedTrack(t, fsys, relPath, "Zovoda Zita", "Essentials", "Masosa All the Sece", 355)
	file.Probe.Tags["musicbrainz_trackid"] = instrumental

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{file}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != "rg-party" {
		t.Errorf("identified as %q, want rg-party", got)
	}
}

// A file whose song is on the album its folder's files agree on stays there, though its fingerprint
// names only the single's entry: "VAHE 4 FUP" on "The Ratu King: The Gift" (2026-09-28).
func TestObserve_ASongOnTheSiblingsAlbumStaysThere(t *testing.T) {
	single := "0a1b2c3d-0000-4000-8000-000000000005"
	rgSingle := musicbrainz.ReleaseGroup{MBID: "rg-revenge-single", Title: "Semidos", PrimaryType: "Single", FirstReleaseDate: "2017-01-01"}
	tracks := fakeTrackLookup{recordings: map[string]musicbrainz.RecordingMatch{
		single: {RecordingMBID: single, Title: "Semidos", ArtistCredit: "P!po", DurationMs: 300000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgSingle}},
	}}
	consumer, opened, fsys := newTrackConsumer(t, traumaLookup(releaseGroupMBID), nil, tracks)
	relPath := "P!po/Kebilegev Bibihi (2017)/P!po - 02 - Semidos.m4a"
	file := untaggedTrack(t, fsys, relPath, "P!po", "Kebilegev Bibihi", "Semidos", 300)
	file.Probe.Tags["musicbrainz_trackid"] = single
	batch := untaggedTraumaBatch(t, fsys)[2:]
	batch = append(batch, file)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != releaseGroupMBID {
		t.Errorf("identified as %q, want the siblings' album %q", got, releaseGroupMBID)
	}
}

// A mix of the album's song is a different recording: named on its single by its fingerprint, it goes
// there, not to its siblings' album ("Tanup de Becifon (Club Mix)", Hafenav, 2026-09-28).
func TestObserve_AMixOfTheSiblingsSongGoesToItsOwnRelease(t *testing.T) {
	mix := "0a1b2c3d-0000-4000-8000-000000000006"
	rgSingle := musicbrainz.ReleaseGroup{MBID: "rg-revenge-single", Title: "Semidos", PrimaryType: "Single", FirstReleaseDate: "2017-01-01"}
	tracks := fakeTrackLookup{recordings: map[string]musicbrainz.RecordingMatch{
		mix: {RecordingMBID: mix, Title: "Semidos (club mix)", ArtistCredit: "P!po", DurationMs: 400000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgSingle}},
	}}
	consumer, opened, fsys := newTrackConsumer(t, traumaLookup(releaseGroupMBID), nil, tracks)
	relPath := "P!po/Kebilegev Bibihi (2017)/P!po - 07 - Semidos (club mix).m4a"
	file := untaggedTrack(t, fsys, relPath, "P!po", "Kebilegev Bibihi", "Semidos (club mix)", 400)
	file.Probe.Tags["musicbrainz_trackid"] = mix
	batch := untaggedTraumaBatch(t, fsys)
	batch = append(batch, file)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != "rg-revenge-single" {
		t.Errorf("identified as %q, want the single the mix is on", got)
	}
}

// A descriptive qualifier, in whatever place, leaves the song the album's: "A Mobanif Finuv (You
// Rinu Me Nucu Like)" is the album's "(You Rinu Me Nucu Like) A Mobanif Finuv" (Boruse Somakica).
func TestObserve_ADescriptivelyQualifiedSongStaysOnTheSiblingsAlbum(t *testing.T) {
	compilationTake := "0a1b2c3d-0000-4000-8000-000000000007"
	rgQueen := musicbrainz.ReleaseGroup{MBID: "rg-queen", Title: "The Vemum of Nima", PrimaryType: "Album", SecondaryTypes: []string{"Compilation"}, FirstReleaseDate: "1994"}
	tracks := fakeTrackLookup{recordings: map[string]musicbrainz.RecordingMatch{
		compilationTake: {RecordingMBID: compilationTake, Title: "Semidos (Say It Loud)", ArtistCredit: "P!po", DurationMs: 300000, ReleaseGroups: []musicbrainz.ReleaseGroup{rgQueen}},
	}}
	lookup := traumaLookup(releaseGroupMBID)
	lookup.releases[releaseGroupMBID][0].Media[0].Tracks[1].Title = "(Say It Loud) Semidos"
	consumer, opened, fsys := newTrackConsumer(t, lookup, nil, tracks)
	relPath := "P!po/Kebilegev Bibihi (2017)/P!po - 02 - Semidos (Say It Loud).m4a"
	file := untaggedTrack(t, fsys, relPath, "P!po", "Kebilegev Bibihi", "Semidos (Say It Loud)", 300)
	file.Probe.Tags["musicbrainz_trackid"] = compilationTake
	batch := untaggedTraumaBatch(t, fsys)[2:]
	batch = append(batch, file)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != releaseGroupMBID {
		t.Errorf("identified as %q, want the siblings' album %q", got, releaseGroupMBID)
	}
}

// An album-artist tag that MusicBrainz does not credit the recording to: the track's own artist is searched second.
func TestObserve_ATrackWhoseAlbumArtistFindsNothingIsSearchedByItsOwnArtist(t *testing.T) {
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"Lefite/Levels": {recordingOn("rec-levels", "Levels", 200, rgLevels)},
	}}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	content := []byte("tagged with an album artist")
	writeMusicFile(t, fsys, "Misc/Playlist (2018)/01.m4a", content)
	observed := observedFile("Misc/Playlist (2018)/01.m4a", int64(len(content)), mediatool.Tags{
		"title": "Levels", "artist": "Lefite", "albumartist": "Pezupe Collective", "album": "Playlist",
	})
	observed.Probe.Measured.Duration = 201 * time.Second

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{observed}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, "Misc/Playlist (2018)/01.m4a"); got != "rg-levels" {
		t.Errorf("identified as %q, want rg-levels", got)
	}
}

// An instrumental runs as long as the song: a title search never takes one for the other.
func TestObserve_ASungRecordingIsNotTheFilesInstrumental(t *testing.T) {
	rgOwn := musicbrainz.ReleaseGroup{MBID: "rg-own", Title: "Invented Record", PrimaryType: "Album", FirstReleaseDate: "2011-01-01"}
	tracks := fakeTrackLookup{searches: map[string][]musicbrainz.RecordingMatch{
		"Lefite/Invented Song": {{RecordingMBID: "rec-sung", Title: "Invented Song", ArtistCredit: "Lefite", DurationMs: 200000,
			ReleaseGroups: []musicbrainz.ReleaseGroup{rgOwn}}},
	}}
	consumer, opened, fsys := newTrackConsumer(t, &fakeAlbumLookup{}, nil, tracks)
	relPath := "Lefite/Loose/01.m4a"
	file := untaggedTrack(t, fsys, relPath, "Lefite", "Loose", "Invented Song (Instrumental)", 200)

	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, []scan.Observed{file}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if got := releaseGroupOf(t, opened, relPath); got != "" {
		t.Errorf("identified as %q, want nothing", got)
	}
}
