package music_test

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"sync"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// askedCatalogue is the fixture catalogue recording every album search it was asked.
type askedCatalogue struct {
	fixtureCatalogue
	mu       sync.Mutex
	searched []string
}

func (c *askedCatalogue) Search(ctx context.Context, priority musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.ReleaseGroupMatch, error) {
	c.mu.Lock()
	c.searched = append(c.searched, artist+"/"+title)
	c.mu.Unlock()
	return c.fixtureCatalogue.Search(ctx, priority, artist, title, limit)
}

// fixtureCase is one fixture folder by name, its files on the shelf the fixture put them on.
func fixtureCase(t *testing.T, name string) fixtureFolder {
	t.Helper()
	for _, folder := range fixtureFolders() {
		if folder.name == name {
			return folder
		}
	}
	t.Fatalf("no fixture folder %q", name)
	return fixtureFolder{}
}

// inPlaceRequest is a scan's question about one fixture folder: a unit of its files, as the scan probed them.
func inPlaceRequest(folder fixtureFolder, audio fixtureAudio) batch.MatchRequest {
	request := batch.MatchRequest{SourcePath: testRoot, RootFolderID: 1, InPlace: true, Scanned: map[string]batch.ScannedFile{}}
	unit := inspect.Unit{Directory: path.Dir(folder.files[0].relPath)}
	for _, file := range folder.files {
		unit.Media = append(unit.Media, inspect.File{RelPath: file.relPath, Class: inspect.ClassMedia})
		request.Scanned[file.relPath] = batch.ScannedFile{Probe: audio.probes[path.Join(testRoot, file.relPath)]}
	}
	request.Units = []inspect.Unit{unit}
	return request
}

func fixtureMatcher(t *testing.T, folders ...fixtureFolder) (music.Matcher, *askedCatalogue, fixtureAudio) {
	t.Helper()
	_, fsys, _ := newTestLibrary(t)
	audio := fixtureLibrary(t, fsys, folders)
	catalogue := &askedCatalogue{fixtureCatalogue: audio.catalogue}
	matcher := music.NewMatcher(music.MatcherConfig{
		Search: catalogue, Albums: catalogue, Tracks: catalogue, Fingerprints: audio, AcoustID: audio, Logger: slog.New(slog.DiscardHandler),
	})
	return matcher, catalogue, audio
}

// A folder of singles named after the compilation they were collected on is that compilation in place, as at import.
func TestMatcher_InPlaceKeepsAFolderNamedAfterItsCompilationWhole(t *testing.T) {
	folder := fixtureCase(t, "compiled singles")
	matcher, _, audio := fixtureMatcher(t, folder)

	matches := matcher.MatchUnits(t.Context(), inPlaceRequest(folder, audio))

	if len(matches) != 1 || matches[0].External == nil || matches[0].External.ExternalID != collected.group() || unplaced(matches[0]) != 0 {
		t.Fatalf("matches = %+v, want the folder as the compilation %s, no file left over", matches, collected.group())
	}
}

// A folder its tags keep whole is matched by them: its name is not asked as a named release, even naming another album.
func TestMatcher_InPlaceAsksAFolderNameOnlyOfAFolderItsTagsSplit(t *testing.T) {
	folder := fixtureCase(t, "text tags")
	for i := range folder.files {
		folder.files[i].relPath = "Velmora Quist - Glass Orchard (2001)/" + path.Base(folder.files[i].relPath)
	}
	matcher, catalogue, audio := fixtureMatcher(t, folder)

	matches := matcher.MatchUnits(t.Context(), inPlaceRequest(folder, audio))

	if len(matches) != 1 || matches[0].External == nil || matches[0].External.ExternalID != weatherAlbum.group() {
		t.Fatalf("matches = %+v, want the album its tags name, %s", matches, weatherAlbum.group())
	}
	// The album pass recalls by the folder's name once; asking it as a named release would search it again.
	slices.Sort(catalogue.searched)
	if want := []string{"Velmora Quist/Glass Orchard", "Velmora Quist/Tin Weather"}; !slices.Equal(catalogue.searched, want) {
		t.Errorf("searched %v, want %v", catalogue.searched, want)
	}
}

// A folder named after a release its files do not fit is matched by its tags, album by album.
func TestMatcher_InPlaceFallsBackToTheTagsWhenTheNamedReleaseDoesNotFit(t *testing.T) {
	const folderName = "Velmora Quist - Lost Reels (2019)"
	folder := fixtureFolder{files: slices.Concat(
		albumFiles(folderName, weatherAlbum, "flac", false, textTags), albumFiles(folderName, orchardAlbum, "flac", false, textTags),
	)}
	// The folder's name names an album of as many tracks, none of them these.
	var reels []trackSpec
	for i := range len(folder.files) {
		reels = append(reels, trackSpec{fmt.Sprintf("Reel %d", i+1), 180 + i})
	}
	reelsAlbum := fixtureAlbum{n: 40, title: "Lost Reels", artist: "Velmora Quist", primary: "Album", date: "2019-05-05", discs: [][]fixtureSong{songs(400, "Velmora Quist", reels...)}}
	_, fsys, _ := newTestLibrary(t)
	audio := fixtureLibrary(t, fsys, []fixtureFolder{folder})
	catalogue := fixtureCatalogue{albums: append(slices.Clone(fixtureCatalogueAlbums), reelsAlbum)}
	// Only whole albums may name the files, so nothing after the album pass can cover for it.
	matcher := music.NewMatcher(music.MatcherConfig{Albums: catalogue, Logger: slog.New(slog.DiscardHandler)})
	if named, err := music.FolderRelease(t.Context(), catalogue, folderName, len(folder.files)); err != nil || named != reelsAlbum.group() {
		t.Fatalf("FolderRelease = %q, %v: the case needs the folder's name to name an album", named, err)
	}

	matches := matcher.MatchUnits(t.Context(), inPlaceRequest(folder, audio))

	if len(matches) != 1 || matches[0].External != nil || unplaced(matches[0]) != 0 {
		t.Fatalf("matches = %+v, want both albums identified, nothing waiting", matches)
	}
}

// Files already identified by their own ids keep them, and the rest follow their tags: a folder name decides only
// for a folder nothing identified.
func TestMatcher_InPlaceKeepsEmbeddedIDsInAFolderNamedAfterACompilation(t *testing.T) {
	folder := fixtureCase(t, "compiled singles")
	folder.files[0].tags = pickedTags(lanternAlbum, 1, 1, lanternSong)
	for i, album := range []fixtureAlbum{lanternAlbum, hymnAlbum, cometAlbum} {
		folder.files[i].want = album.group()
	}
	opened, fsys, fake := newTestLibrary(t)
	audio := fixtureLibrary(t, fsys, []fixtureFolder{folder})
	attempts := library.NewAttempts(opened)
	consumer := music.NewConsumer(music.ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened),
		Unidentified: library.NewUnidentified(opened), Attempts: &attempts,
		Matcher: music.NewMatcher(music.MatcherConfig{Search: audio.catalogue, Albums: audio.catalogue}),
		Clock:   fake, Logger: slog.New(slog.DiscardHandler),
	})

	scanFixture(t, consumer, []fixtureFolder{folder}, audio)

	if got := scanOutcomes(t, opened, []fixtureFolder{folder})[folder.name]; got != (folderOutcome{Matched: 3}) {
		t.Errorf("outcome = %v, want each file on its own single", got)
	}
}

// The import's question, asked of the Matcher with what was read of the files, is answered by the unit chain.
func TestMatcher_ImportUnitsAreMatchedFromWhatWasRead(t *testing.T) {
	folder := fixtureCase(t, "text tags")
	matcher, _, audio := fixtureMatcher(t, folder)
	request := inPlaceRequest(folder, audio)
	request.InPlace = false

	matches := matcher.MatchUnits(t.Context(), request)

	want := model.ExternalID{Provider: music.ProviderReleaseGroup, ExternalID: weatherAlbum.group(), Confidence: matches[0].Confidence}
	if len(matches) != 1 || matches[0].External == nil || *matches[0].External != want || matches[0].Confidence < music.DefaultAmbiguityThreshold {
		t.Fatalf("matches = %+v, want the album %s", matches, weatherAlbum.group())
	}
}

// The import's Matcher answers a scan's question the way the scan's own does.
func TestImporter_MatchUnitsInPlaceIsTheMatchersAnswer(t *testing.T) {
	folder := fixtureCase(t, "mixed")
	matcher, _, audio := fixtureMatcher(t, folder)
	importer := music.NewImporter(music.ImporterConfig{
		Tool: audio, Search: audio.catalogue, Albums: audio.catalogue, AcoustID: audio, Logger: slog.New(slog.DiscardHandler),
	})
	request := inPlaceRequest(folder, audio)

	got, want := importer.MatchUnits(t.Context(), request), matcher.MatchUnits(t.Context(), request)

	untagged := folder.files[4].relPath
	if len(got) != 1 || got[0].External != nil || !got[0].Files[untagged].Unplaced || unplaced(got[0]) != 1 ||
		len(want) != 1 || !want[0].Files[untagged].Unplaced || unplaced(want[0]) != 1 {
		t.Fatalf("importer = %+v, matcher = %+v, want both to leave only the untagged file waiting", got, want)
	}
}

// A unit is the album its files resolved to only when every file did: one tagged track among strangers names none.
func TestMatcher_InPlaceNamesNoAlbumForAUnitWithFilesWaiting(t *testing.T) {
	folder := fixtureFolder{files: slices.Concat(
		albumFiles("Misc", orchardAlbum, "flac", false, pickedTags)[:1],
		fixtureCase(t, "unknown").files[:2],
	)}
	for i := range folder.files {
		folder.files[i].relPath = "Misc/" + path.Base(folder.files[i].relPath)
	}
	matcher, _, audio := fixtureMatcher(t, folder)

	matches := matcher.MatchUnits(t.Context(), inPlaceRequest(folder, audio))

	if len(matches) != 1 || matches[0].External != nil || unplaced(matches[0]) != 2 {
		t.Fatalf("matches = %+v, want no album for the unit and both strangers waiting", matches)
	}
	for _, file := range folder.files[1:] {
		candidates := matches[0].Files[file.relPath].Candidates
		if len(candidates) == 0 || candidates[0].ExternalID.ExternalID != orchardAlbum.group() {
			t.Errorf("candidates of %s = %+v, want the tagged track's album offered", file.relPath, candidates)
		}
	}
}

// unplaced counts the files of a match that wait for a person.
func unplaced(match batch.UnitMatch) int {
	count := 0
	for _, file := range match.Files {
		if file.Unplaced {
			count++
		}
	}
	return count
}
