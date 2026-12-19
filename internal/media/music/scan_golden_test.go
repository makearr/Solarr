package music_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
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

// goldenPath holds the whole outcome of two sweeps of the fixture library; delete it to record the current behaviour.
const goldenPath = "testdata/scan_golden.txt"

// errOutage is a metadata source that does not answer.
var errOutage = errors.New("source unavailable")

// outageCatalogue is the fixture's MusicBrainz down for one artist: every lookup naming them fails.
type outageCatalogue struct{ fixtureCatalogue }

const outageArtist = "Dorrel Nask"

// recordingOutageArtist's albums are searched fine; only the recordings lookup of the track pass fails for them.
const recordingOutageArtist = "Wenna Lusk"

func (c outageCatalogue) Search(ctx context.Context, p musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.ReleaseGroupMatch, error) {
	if fold(artist) == fold(outageArtist) {
		return nil, errOutage
	}
	return c.fixtureCatalogue.Search(ctx, p, artist, title, limit)
}

func (c outageCatalogue) SearchRecordings(ctx context.Context, p musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.RecordingMatch, error) {
	if fold(artist) == fold(outageArtist) || fold(artist) == fold(recordingOutageArtist) {
		return nil, errOutage
	}
	return c.fixtureCatalogue.SearchRecordings(ctx, p, artist, title, limit)
}

var (
	kettleAlbum = fixtureAlbum{n: 14, title: "Kettle Static", artist: "Orla Venn", primary: "Album", date: "2018-02-02", discs: [][]fixtureSong{
		songs(300, "Orla Venn", trackSpec{"Steam Letter", 201}, trackSpec{"Copper Lid", 233}, trackSpec{"Whistle Hour", 189}, trackSpec{"Cold Spout", 247}),
	}}
	sideAlbum = fixtureAlbum{n: 15, title: "Side Roads", artist: "Pell Dorran", primary: "Album", date: "1979-06-06", discs: [][]fixtureSong{
		songs(310, "Pell Dorran", trackSpec{"Gravel Verse", 211}, trackSpec{"Hedge Line", 198}, trackSpec{"Toll House", 256},
			trackSpec{"Milestone", 222}, trackSpec{"Verge Light", 239}, trackSpec{"Last Lay-by", 284}),
	}}
)

// unreadableVideo is a video file ffprobe cannot read: never registered.
const unreadableVideo = "Velmora Quist - Broken.mkv"

// goldenFolders are the fixture's folders and the cases they do not cover yet.
func goldenFolders() []fixtureFolder {
	releaseOnly := albumFiles("Mirelle Dask/Harbor Static (release ids)", staticAlbum, "flac", false, func(album fixtureAlbum, _, track int, song fixtureSong) mediatool.Tags {
		return mediatool.Tags{"title": song.title, "tracknumber": fmt.Sprint(track), "musicbrainz_albumid": album.release()}
	})
	retired := albumFiles("Velmora Quist/Glass Orchard (retired id)", orchardAlbum, "flac", false, func(album fixtureAlbum, disc, track int, song fixtureSong) mediatool.Tags {
		tags := textTags(album, disc, track, song)
		tags["musicbrainz_releasegroupid"] = fixtureID(kindGroup, 999)
		return tags
	})
	tooFew := albumFiles("Ivo Strand/Odds", circuitAlbum, "flac", false, pickedTags)[:1]
	for i, title := range []string{"Static One", "Static Two", "Static Three"} {
		tooFew = append(tooFew, fixtureFile{relPath: fmt.Sprintf("Ivo Strand/Odds/x%02d %s.flac", i+1, title), tags: mediatool.Tags{}, unheard: true})
	}
	var outage []fixtureFile
	for i, title := range []string{"Grey Signal", "Dead Air"} {
		outage = append(outage, fixtureFile{
			relPath: fmt.Sprintf("%s/Off Air/%02d %s.flac", outageArtist, i+1, title), unheard: true,
			tags: mediatool.Tags{"title": title, "artist": outageArtist, "albumartist": outageArtist, "album": "Off Air", "tracknumber": fmt.Sprint(i + 1)},
		})
	}
	trackOutage := []fixtureFile{{
		relPath: recordingOutageArtist + "/Loose/Hollow Bell.flac", unheard: true,
		tags: mediatool.Tags{"title": "Hollow Bell", "artist": recordingOutageArtist},
	}}
	claimed := albumFiles("Brask Elm - Quiet Engines (2011) [FLAC 24bit WEB]", enginesAlbum, "flac", false, textTags)
	video := []fixtureFile{{
		relPath: "Velmora Quist/Videos/Velmora Quist - Lantern Field (Live).mkv",
		tags:    mediatool.Tags{"artist": "Velmora Quist", "title": "Lantern Field (Live)"},
	}, {
		relPath: "Velmora Quist/Videos/" + unreadableVideo, tags: mediatool.Tags{"artist": "Velmora Quist", "title": "Broken"},
	}}
	// An upgrade left the old format beside the new: the copies are one tracklist.
	formats := slices.Concat(
		albumFiles("Orla Venn/Kettle Static (2018)", kettleAlbum, "mp3", false, textTags),
		albumFiles("Orla Venn/Kettle Static (2018)", kettleAlbum, "flac", false, textTags),
	)
	// A vinyl rip numbers its tracks by side.
	vinyl := albumFiles("Pell Dorran/Side Roads (1979)", sideAlbum, "flac", false, func(album fixtureAlbum, disc, track int, song fixtureSong) mediatool.Tags {
		tags := textTags(album, disc, track, song)
		tags["tracknumber"] = fmt.Sprintf("%c%d", 'A'+rune((track-1)/3), (track-1)%3+1)
		return tags
	})
	folders := fixtureFolders()
	extra := []fixtureFolder{
		{name: "two formats", files: formats}, {name: "vinyl", files: vinyl},
		{name: "release id only", files: releaseOnly}, {name: "retired group", files: retired},
		{name: "too few", files: tooFew}, {name: "outage", files: outage}, {name: "track outage", files: trackOutage}, {name: "claimed", files: claimed},
		{name: "video", files: video},
	}
	for i := range extra {
		for j := range extra[i].files {
			extra[i].files[j].relPath = fmt.Sprintf("shelf-%02d/%s", len(folders)+i+1, extra[i].files[j].relPath)
		}
	}
	return append(folders, extra...)
}

// goldenSweep observes every file, one batch per shelf as a sweep hands a directory tree over.
func goldenSweep(t *testing.T, consumer music.Consumer, folders []fixtureFolder, audio fixtureAudio, tagsOf func(fixtureFile) mediatool.Tags) {
	t.Helper()
	byShelf := map[string][]scan.Observed{}
	var shelves []string
	for _, folder := range folders {
		for _, file := range folder.files {
			shelf := strings.SplitN(file.relPath, "/", 2)[0]
			if byShelf[shelf] == nil {
				shelves = append(shelves, shelf)
			}
			observed := observedFile(file.relPath, int64(len("audio of "+file.relPath)), nil)
			observed.Probe = audio.probes[path.Join(testRoot, file.relPath)]
			observed.Probe.Tags = tagsOf(file)
			byShelf[shelf] = append(byShelf[shelf], observed)
		}
	}
	sort.Strings(shelves)
	root := settings.RootFolder{ID: 1, Path: testRoot, Online: true, Writable: true}
	for _, shelf := range shelves {
		if err := consumer.Observe(t.Context(), root, discoveryCategoryID, byShelf[shelf]); err != nil {
			t.Fatalf("Observe %s: %v", shelf, err)
		}
	}
}

// TestScanGolden_TwoSweepsOfTheFixtureLibrary pins everything a music scan records: works and their ids, editions, files,
// the Review queue with its candidates, attempts, wanted items and their monitoring, alignment, credits, claimed
// attributes and file dates; the second sweep follows enrichment, a person's identification and newly heard audio.
func TestScanGolden_TwoSweepsOfTheFixtureLibrary(t *testing.T) {
	opened, fsys, fake := newTestLibrary(t)
	folders := goldenFolders()
	audio := fixtureLibrary(t, fsys, folders)
	audio.catalogue.albums = append(slices.Clone(fixtureCatalogueAlbums), kettleAlbum, sideAlbum)
	for absolute, probe := range audio.probes {
		if path.Base(absolute) == unreadableVideo {
			probe.Err = errors.New("ffprobe could not read it")
			audio.probes[absolute] = probe
		}
	}
	catalogue := outageCatalogue{audio.catalogue}
	attempts := library.NewAttempts(opened)
	desired := library.NewDesired(opened)
	people := library.NewPeople(opened)
	fileManagement := settings.DefaultFileManagement
	fileManagement.ChangeFileDate = settings.FileDateReleaseDate
	consumer := music.NewConsumer(music.ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened),
		Unidentified: library.NewUnidentified(opened), Attempts: &attempts,
		Matcher: music.NewMatcher(music.MatcherConfig{
			Search: catalogue, Albums: catalogue, Tracks: catalogue, Fingerprints: audio, AcoustID: audio,
			Logger: slog.New(slog.DiscardHandler),
		}),
		Clock: fake, Logger: slog.New(slog.DiscardHandler),
		Desired: &desired, People: &people, DefaultProfileID: 99,
		Categories: fakeCategories{discoveryCategoryID: {
			ID: discoveryCategoryID, MonitorDiscovered: settings.MonitorDiscoveredMonitored, FileManagement: fileManagement,
		}},
	})
	ownTags := func(file fixtureFile) mediatool.Tags { return file.tags }
	goldenSweep(t, consumer, folders, audio, ownTags)
	var dump strings.Builder
	dump.WriteString("== after the first sweep\n")
	dump.WriteString(goldenDump(t, opened, fsys))

	// Enrichment brings every identified album's tracklist.
	for _, album := range audio.catalogue.albums {
		workID, found, err := library.NewIdentity(opened).WorkByExternalID(t.Context(), music.ProviderReleaseGroup, album.group())
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			continue
		}
		for d, disc := range album.discs {
			for p, song := range disc {
				createWorkPart(t, opened, workID, fmt.Sprintf("disc%d:track%d", d+1, p+1), fmt.Sprintf("%04d%04d", d+1, p+1), song.title)
			}
		}
	}
	// A person identifies one file of an unknown folder; the next sweep reads ids in it that would say otherwise.
	manual := folderFiles(folders, "unknown")[0]
	manualID := mediaObjectOf(t, opened, manual.relPath)
	orchardWork, _, err := library.NewIdentity(opened).WorkByExternalID(t.Context(), music.ProviderReleaseGroup, orchardAlbum.group())
	if err != nil {
		t.Fatal(err)
	}
	if err := library.NewUnidentified(opened).RecordManual(t.Context(), manualID, orchardWork, fake.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	// The audio of an unverified album becomes known: the second sweep identifies it and lets the local album go.
	for _, file := range folderFiles(folders, "untagged discs") {
		audio.heard[path.Join(testRoot, file.relPath)] = *file.song
	}
	fake.Advance(36 * time.Hour)
	goldenSweep(t, consumer, folders, audio, func(file fixtureFile) mediatool.Tags {
		if file.relPath == manual.relPath {
			return pickedTags(enginesAlbum, 1, 1, enginesSongs[0])
		}
		return file.tags
	})
	dump.WriteString("== after the second sweep\n")
	dump.WriteString(goldenDump(t, opened, fsys))

	got := dump.String()
	want, err := os.ReadFile(goldenPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("recorded %s", goldenPath)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		gotLines, wantLines := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		for i := 0; i < max(len(gotLines), len(wantLines)); i++ {
			g, w := "", ""
			if i < len(gotLines) {
				g = gotLines[i]
			}
			if i < len(wantLines) {
				w = wantLines[i]
			}
			if g != w {
				t.Fatalf("golden differs at line %d:\n got: %s\nwant: %s", i+1, g, w)
			}
		}
	}
}

func folderFiles(folders []fixtureFolder, name string) []fixtureFile {
	for _, folder := range folders {
		if folder.name == name {
			return folder.files
		}
	}
	return nil
}

func mediaObjectOf(t *testing.T, opened *store.Store, relPath string) int64 {
	t.Helper()
	var id int64
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT media_object_id FROM library_path WHERE rel_path = ?`, relPath).Scan(&id); err != nil {
		t.Fatalf("media object of %s: %v", relPath, err)
	}
	return id
}

// goldenTables are the tables a scan writes, dumped whole with every internal id replaced by what it names.
var goldenTables = []string{
	"work", "work_external_id", "work_root_folder", "work_file", "edition", "edition_external_id",
	"identification_queue", "identification_attempt", "manual_identification", "identification_hold",
	"desired_item", "desired_item_file", "file_track_claim", "work_part", "credit", "person", "person_external_id",
	"person_library", "media_object", "library_path",
}

// goldenDump is the tables as sorted lines, ids named: a work by its external ids, a file by its path, an edition by
// its work and label, an item by its work and ref, a person by name, attributes by their hash.
func goldenDump(t *testing.T, opened *store.Store, fsys *fsx.Mem) string {
	t.Helper()
	read := opened.Read()
	names := map[string]map[int64]string{
		"work": keyed(t, read, `SELECT w.id, COALESCE((SELECT group_concat(x, ' ') FROM (SELECT provider || '=' || external_id AS x
			FROM work_external_id WHERE work_id = w.id ORDER BY 1)), 'title=' || w.canonical_title) FROM work w`),
		"media_object": keyed(t, read, `SELECT media_object_id, MIN(rel_path) FROM library_path GROUP BY media_object_id`),
		"person":       keyed(t, read, `SELECT id, name FROM person`),
		"attributes":   keyed(t, read, `SELECT id, attr_hash FROM media_attributes`),
	}
	names["edition"] = keyed(t, read, `SELECT id, work_id || '|' || kind || '|' || label FROM edition`)
	for id, key := range names["edition"] {
		parts := strings.SplitN(key, "|", 2)
		var workID int64
		_, _ = fmt.Sscan(parts[0], &workID)
		names["edition"][id] = names["work"][workID] + "|" + parts[1]
	}
	names["item"] = keyed(t, read, `SELECT id, work_id || '|' || category_id || '|' || media_ref FROM desired_item`)
	names["part"] = keyed(t, read, `SELECT id, work_id || '|' || media_ref FROM work_part`)
	for _, kind := range []string{"item", "part"} {
		for id, key := range names[kind] {
			parts := strings.SplitN(key, "|", 2)
			var workID int64
			_, _ = fmt.Sscan(parts[0], &workID)
			names[kind][id] = names["work"][workID] + "|" + parts[1]
		}
	}
	idOf := map[string]string{
		"work_id": "work", "owner_work_id": "work", "media_object_id": "media_object", "edition_id": "edition",
		"desired_item_id": "item", "person_id": "person", "lead_person_id": "person", "part_id": "part",
		"claimed_attributes_id": "attributes", "measured_attributes_id": "attributes",
	}
	ownID := map[string]string{
		"work": "work", "edition": "edition", "desired_item": "item", "work_part": "part", "person": "person",
		"media_object": "media_object",
	}
	var out strings.Builder
	for _, table := range goldenTables {
		for _, line := range dumpTable(t, read, table, names, idOf, ownID[table]) {
			out.WriteString(line + "\n")
		}
	}
	paths := make([]string, 0, len(names["media_object"]))
	for _, relPath := range names["media_object"] {
		paths = append(paths, relPath)
	}
	sort.Strings(paths)
	for _, relPath := range paths {
		info, err := fsys.Stat(path.Join(testRoot, relPath))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&out, "mtime: %s %s\n", relPath, info.ModTime.UTC().Format(time.RFC3339))
	}
	return out.String()
}

// dumpTable is one table's rows as sorted lines, ids named; own names the kind of its id column, "" drops it.
func dumpTable(t *testing.T, read *sql.DB, table string, names map[string]map[int64]string, idOf map[string]string, own string) []string {
	t.Helper()
	columns := tableColumns(t, read, table)
	rows, err := read.QueryContext(t.Context(), "SELECT "+strings.Join(columns, ", ")+" FROM "+table)
	if err != nil {
		t.Fatalf("dump %s: %v", table, err)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatalf("dump %s: %v", table, err)
		}
		fields := make([]string, 0, len(columns))
		for i, column := range columns {
			value := "NULL"
			if values[i].Valid {
				value = values[i].String
			}
			kind := idOf[column]
			if column == "id" {
				if kind = own; kind == "" {
					continue
				}
			}
			if kind != "" && values[i].Valid {
				var id int64
				_, _ = fmt.Sscan(values[i].String, &id)
				value = "<" + names[kind][id] + ">"
			}
			fields = append(fields, column+"="+value)
		}
		lines = append(lines, table+": "+strings.Join(fields, " "))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return lines
}

func keyed(t *testing.T, read *sql.DB, query string) map[int64]string {
	t.Helper()
	rows, err := read.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var name sql.NullString
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		names[id] = name.String
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

func tableColumns(t *testing.T, read *sql.DB, table string) []string {
	t.Helper()
	rows, err := read.QueryContext(t.Context(), "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(columns) == 0 {
		t.Fatalf("no table %s", table)
	}
	return columns
}

// TestUnitMatch_CarriesEverythingTheScanRecords holds every fixture folder's in-place answer to the batch result it
// summarises: what the shared consumer records from it is what the music scan recorded.
func TestUnitMatch_CarriesEverythingTheScanRecords(t *testing.T) {
	_, fsys, _ := newTestLibrary(t)
	folders := goldenFolders()
	audio := fixtureLibrary(t, fsys, folders)
	audio.catalogue.albums = append(slices.Clone(fixtureCatalogueAlbums), kettleAlbum, sideAlbum)
	catalogue := outageCatalogue{audio.catalogue}
	matcher := music.NewMatcher(music.MatcherConfig{
		Search: catalogue, Albums: catalogue, Tracks: catalogue, Fingerprints: audio, AcoustID: audio, Logger: slog.New(slog.DiscardHandler),
	})
	byDirectory := map[string][]scan.Observed{}
	var directories []string
	for _, folder := range folders {
		for _, file := range folder.files {
			if music.IsVideoFile(file.relPath) {
				continue
			}
			directory := path.Dir(file.relPath)
			if byDirectory[directory] == nil {
				directories = append(directories, directory)
			}
			observed := observedFile(file.relPath, int64(len("audio of "+file.relPath)), nil)
			observed.Probe = audio.probes[path.Join(testRoot, file.relPath)]
			byDirectory[directory] = append(byDirectory[directory], observed)
		}
	}
	root := settings.RootFolder{ID: 1, Path: testRoot, Online: true}
	for _, directory := range directories {
		for _, loss := range music.UnitMatchLosses(t.Context(), matcher, root, discoveryCategoryID, byDirectory[directory]) {
			t.Errorf("%s", loss)
		}
	}
}

// cuttingCatalogue ends the scan's time slice when asked about one artist, as a slow lookup does.
type cuttingCatalogue struct {
	fixtureCatalogue
	cut func()
}

const cutArtist = "Sabe Torrin"

func (c cuttingCatalogue) Search(ctx context.Context, p musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.ReleaseGroupMatch, error) {
	if fold(artist) == fold(cutArtist) {
		c.cut()
		return nil, ctx.Err()
	}
	return c.fixtureCatalogue.Search(ctx, p, artist, title, limit)
}

// A slice ending in one folder's lookups keeps the folders recorded before it: the next slice starts at that folder.
func TestObserve_ASliceEndingMidBatchKeepsTheFoldersBeforeIt(t *testing.T) {
	opened, fsys, fake := newTestLibrary(t)
	cut := []fixtureFile{{relPath: cutArtist + "/Slow/01 Late.flac", tags: mediatool.Tags{"title": "Late", "artist": cutArtist, "album": "Slow"}, unheard: true}}
	folders := []fixtureFolder{
		{name: "clean", files: albumFiles("Velmora Quist/Glass Orchard (2001)", orchardAlbum, "flac", false, pickedTags)},
		{name: "cut", files: cut},
	}
	audio := fixtureLibrary(t, fsys, folders)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	catalogue := cuttingCatalogue{fixtureCatalogue: audio.catalogue, cut: cancel}
	consumer := music.NewConsumer(music.ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened), Unidentified: library.NewUnidentified(opened),
		Matcher: music.NewMatcher(music.MatcherConfig{Search: catalogue, Albums: catalogue, Logger: slog.New(slog.DiscardHandler)}),
		Clock:   fake, Logger: slog.New(slog.DiscardHandler),
	})
	var batch []scan.Observed
	for _, folder := range folders {
		for _, file := range folder.files {
			observed := observedFile(file.relPath, int64(len("audio of "+file.relPath)), nil)
			observed.Probe = audio.probes[path.Join(testRoot, file.relPath)]
			batch = append(batch, observed)
		}
	}
	if err := consumer.Observe(ctx, settings.RootFolder{ID: 1, Path: testRoot, Online: true}, 0, batch); !errors.Is(err, context.Canceled) {
		t.Fatalf("Observe = %v, want the slice's end", err)
	}
	outcomes := scanOutcomes(t, opened, folders)
	if outcomes["clean"].Matched != 6 || outcomes["cut"] != (folderOutcome{Unidentified: 1}) {
		t.Errorf("outcomes %v, want the first folder recorded and the cut one left for the next slice", outcomes)
	}
}
