package library_test

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// One song on its album as a flac and on a compilation as a 96 kbit mp3 is one track twice, whatever the bytes are.
func TestDuplicates_FindsTheSameTrackInDifferentFormatsAndLeavesDifferentOnesAlone(t *testing.T) {
	opened, _ := newLibrary(t)
	type file struct {
		album, title, codec string
		duration            int64
		bitrate             int64
		path                string
	}
	files := []file{
		{"Album", "Song (Remastered 2011)", "flac", 215_000, 900_000, "Album/01.flac"},
		{"Compilation", "Song", "mp3", 216_500, 96_000, "Comp/07.mp3"},
		{"Album", "Other", "flac", 180_000, 900_000, "Album/02.flac"},
		{"Compilation", "Other", "mp3", 240_000, 96_000, "Comp/08.mp3"}, // a different length: another recording
		{"Compilation", "Song", "mp3", 0, 96_000, "Comp/09.mp3"},        // no measured length: cannot be told apart
		// Three takes of one length are three recordings: a bracketed mix or instrumental is not a release note.
		{"Single", "Lantern (12\" Version)", "flac", 380_000, 900_000, "Single/01.flac"},
		{"Single", "Lantern (Dub Mix)", "flac", 382_000, 900_000, "Single/03.flac"},
		{"Single", "Lantern [Instrumental]", "flac", 379_000, 900_000, "Single/04.flac"},
	}
	works := map[string]int64{}
	items := map[string]int64{}
	for _, f := range files {
		if _, ok := works[f.album]; !ok {
			works[f.album] = createWork(t, opened, "music", f.album).ID
			items[f.album] = createDesired(t, opened, works[f.album], "SET", 10).ID
		}
	}
	for index, f := range files {
		ref := fmt.Sprintf("1:%d", index+1)
		createPart(t, opened, works[f.album], ref, fmt.Sprintf("%03d", index), f.title)
		object := createObject(t, opened, fmt.Sprintf("h%d", index), 1000+int64(index))
		attributes := intern(t, opened, "attr-"+f.codec, "")
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := librarydb.New(tx).AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: object.ID, RootFolderID: 1, RelPath: f.path, LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
			}); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE media_object SET duration_ms = ?, overall_bitrate = ?, measured_attributes_id = ? WHERE id = ?`,
				sql.NullInt64{Int64: f.duration, Valid: f.duration > 0}, f.bitrate, attributes.ID, object.ID)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		attach(t, opened, items[f.album], object.ID, "primary", ref)
	}

	groups, err := library.NewDuplicates(opened).Groups(t.Context(), 1, []int64{1}, 50, true)
	if err != nil {
		t.Fatalf("Groups: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %+v, want one: Song as a flac and an mp3", groups)
	}
	var paths []string
	for _, copy := range groups[0].Copies {
		paths = append(paths, copy.Paths[0].RelPath)
	}
	if len(paths) != 2 || paths[0] != "Album/01.flac" || paths[1] != "Comp/07.mp3" {
		t.Errorf("copies = %v, want the flac and the 96k mp3 of Song", paths)
	}
}

// Two episodes that share a title apart from a bracketed number and run the same length are two episodes, not a
// duplicate; only two files on one episode record are.
func TestDuplicates_VideoIsToldApartByEpisodeRecordNotByTitle(t *testing.T) {
	opened, _ := newLibrary(t)
	work := createWork(t, opened, "tv", "Show").ID
	item := createDesired(t, opened, work, "SET", 10).ID
	type file struct{ ref, title, path string }
	files := []file{
		{"s24e01", "Auditions (1)", "Show/S24E01.mp4"},
		{"s24e04", "Auditions (4)", "Show/S24E04.mp4"},
		{"s24e05", "Finale", "Show/S24E05.mkv"},
		{"s24e05", "Finale", "Show/S24E05 (1).mkv"},
	}
	parts := map[string]bool{}
	for index, f := range files {
		if !parts[f.ref] {
			createPart(t, opened, work, f.ref, fmt.Sprintf("%03d", index), f.title)
			parts[f.ref] = true
		}
		object := createObject(t, opened, fmt.Sprintf("v%d", index), 1000+int64(index))
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := librarydb.New(tx).AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: object.ID, RootFolderID: 1, RelPath: f.path, LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
			}); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE media_object SET duration_ms = 2700000 WHERE id = ?`, object.ID)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		attach(t, opened, item, object.ID, "primary", f.ref)
	}
	groups, err := library.NewDuplicates(opened).Groups(t.Context(), 1, []int64{1}, 50, false)
	if err != nil {
		t.Fatalf("Groups: %v", err)
	}
	if len(groups) != 1 || len(groups[0].Copies) != 2 || groups[0].Copies[0].Paths[0].RelPath[:10] != "Show/S24E0" {
		t.Fatalf("groups = %+v, want only the two files of S24E05", groups)
	}
	for _, copy := range groups[0].Copies {
		if copy.Paths[0].RelPath != "Show/S24E05.mkv" && copy.Paths[0].RelPath != "Show/S24E05 (1).mkv" {
			t.Errorf("unexpected copy %q", copy.Paths[0].RelPath)
		}
	}
}

// Two editions of a film are not duplicates of each other, however alike their files (Invariant 10).
func TestDuplicates_EditionsOfAWorkAreNotDuplicates(t *testing.T) {
	opened, _ := newLibrary(t)
	work := createWork(t, opened, "movie", "Film").ID
	createPart(t, opened, work, "film", "001", "Film")
	theatrical := createDesired(t, opened, work, "SINGLE", 1).ID
	extended := createDesired(t, opened, work, "SINGLE", 1).ID
	for index, item := range []int64{theatrical, extended} {
		object := createObject(t, opened, fmt.Sprintf("e%d", index), 1000+int64(index))
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := librarydb.New(tx).AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: object.ID, RootFolderID: 1, RelPath: fmt.Sprintf("Film/%d.mkv", index), LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
			}); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO edition (id, work_id, kind, label) VALUES (?, ?, 'cut', ?)`, index+1, work, fmt.Sprint(index)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE desired_item SET edition_id = ? WHERE id = ?`, index+1, item); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE media_object SET duration_ms = 7200000 WHERE id = ?`, object.ID)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		attach(t, opened, item, object.ID, "primary", "film")
	}
	groups, err := library.NewDuplicates(opened).Groups(t.Context(), 1, []int64{1}, 50, false)
	if err != nil || len(groups) != 0 {
		t.Fatalf("Groups = %+v, %v; want none", groups, err)
	}
}

// One song on the original album (edition 5) and on a compilation (edition 9) is still one song twice by name (DUP-2).
func TestDuplicates_ByNameFindsTheSameSongOnTwoEditions(t *testing.T) {
	opened, _ := newLibrary(t)
	for index, album := range []string{"Original", "Compilation"} {
		work := createWork(t, opened, "music", album).ID
		item := createDesired(t, opened, work, "SET", 1).ID
		ref := "1:1"
		createPart(t, opened, work, ref, "001", "Song")
		object := createObject(t, opened, fmt.Sprintf("s%d", index), 1000+int64(index))
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := librarydb.New(tx).AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: object.ID, RootFolderID: 1, RelPath: fmt.Sprintf("%s/01.flac", album), LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
			}); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO edition (id, work_id, kind, label) VALUES (?, ?, 'release', ?)`, 5+4*index, work, album); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE desired_item SET edition_id = ? WHERE id = ?`, 5+4*index, item); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE media_object SET duration_ms = 200000 WHERE id = ?`, object.ID)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		attach(t, opened, item, object.ID, "primary", ref)
	}
	groups, err := library.NewDuplicates(opened).Groups(t.Context(), 1, []int64{1}, 50, true)
	if err != nil || len(groups) != 1 || len(groups[0].Copies) != 2 {
		t.Fatalf("Groups = %+v, %v; want one group of the two copies", groups, err)
	}
}

// Fingerprints decide whenever both files have one: a song retitled on a compilation is still the same audio, and two
// studio and live takes of one title are not.
func TestDuplicates_AudioFingerprintsDecideBeforeTitles(t *testing.T) {
	opened, _ := newLibrary(t)
	studio := sample(900, 11)
	type file struct {
		title string
		print []uint32
		path  string
	}
	files := []file{
		{"Lantern", studio, "A/01.flac"},
		{"Lantern (Radio Edit)", noisy(studio, 2, 3), "B/05.mp3"}, // same audio, another title
		{"Lantern", sample(900, 12), "C/02.flac"},                 // same title, other audio: a live take
		{"Quiet", nil, "A/02.flac"},                               // no fingerprint yet: titles decide
		{"Quiet", nil, "B/06.mp3"},
	}
	album := createWork(t, opened, "music", "Album")
	item := createDesired(t, opened, album.ID, "SET", 10).ID
	for index, f := range files {
		ref := fmt.Sprintf("1:%d", index+1)
		createPart(t, opened, album.ID, ref, fmt.Sprintf("%03d", index), f.title)
		object := createObject(t, opened, fmt.Sprintf("h%d", index), 1000+int64(index))
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := librarydb.New(tx).AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
				MediaObjectID: object.ID, RootFolderID: 1, RelPath: f.path, LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
			}); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE media_object SET duration_ms = 200000 WHERE id = ?`, object.ID)
			if err != nil || f.print == nil {
				return err
			}
			return librarydb.New(tx).SetAudioFingerprint(ctx, librarydb.SetAudioFingerprintParams{MediaObjectID: object.ID, AudioFp: library.EncodeFingerprint(f.print)})
		})
		if err != nil {
			t.Fatal(err)
		}
		attach(t, opened, item, object.ID, "primary", ref)
	}

	// A further copy beside the album's file covers no track; its fingerprint still puts it with the song.
	loose := createObject(t, opened, "loose", 5000)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := librarydb.New(tx).AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
			MediaObjectID: loose.ID, RootFolderID: 1, RelPath: "D/01.ogg", LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
		}); err != nil {
			return err
		}
		if err := librarydb.New(tx).LinkWorkFile(ctx, librarydb.LinkWorkFileParams{WorkID: album.ID, MediaObjectID: loose.ID, FirstSeenAt: 1}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE media_object SET duration_ms = 200000 WHERE id = ?`, loose.ID); err != nil {
			return err
		}
		return librarydb.New(tx).SetAudioFingerprint(ctx, librarydb.SetAudioFingerprintParams{MediaObjectID: loose.ID, AudioFp: library.EncodeFingerprint(noisy(studio, 3, 5))})
	})
	if err != nil {
		t.Fatal(err)
	}

	groups, err := library.NewDuplicates(opened).Groups(t.Context(), 1, []int64{1}, 50, true)
	if err != nil {
		t.Fatalf("Groups: %v", err)
	}
	var got [][]string
	for _, group := range groups {
		var paths []string
		for _, copy := range group.Copies {
			paths = append(paths, copy.Paths[0].RelPath)
		}
		slices.Sort(paths)
		got = append(got, paths)
	}
	slices.SortFunc(got, func(a, b []string) int { return strings.Compare(a[0], b[0]) })
	want := [][]string{{"A/01.flac", "B/05.mp3", "D/01.ogg"}, {"A/02.flac", "B/06.mp3"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %v, want %v", got, want)
	}
}

// More files of one length than one read of fingerprints brings in: a pair at the two ends is still found.
func TestDuplicates_FindsAPairFurtherApartThanOneReadOfFingerprints(t *testing.T) {
	opened, _ := newLibrary(t)
	const files = 450
	work := createWork(t, opened, "music", "Long Box").ID
	item := createDesired(t, opened, work, "SET", files).ID
	same := sample(300, 5000)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for index := range files {
			fingerprint := sample(300, int64(index))
			if index == 0 || index == files-1 {
				fingerprint = same
			}
			id, err := queries.CreateMediaObject(ctx, librarydb.CreateMediaObjectParams{SizeBytes: 1000, QuickHash: fmt.Sprint(index), FirstSeenAt: 1})
			if err != nil {
				return err
			}
			for _, statement := range []struct {
				sql  string
				args []any
			}{
				{"UPDATE media_object SET duration_ms = ? WHERE id = ?", []any{200_000 + index, id}},
				{"INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (?, 1, ?, 'primary', 1, 1)", []any{id, fmt.Sprintf("%d.flac", index)}},
				{"INSERT INTO work_part (work_id, media_ref, sort_key, title) VALUES (?, ?, ?, ?)", []any{work, fmt.Sprintf("1:%d", index), fmt.Sprintf("%04d", index), fmt.Sprintf("Track %d", index)}},
				{"INSERT INTO desired_item_file (desired_item_id, media_object_id, role, media_ref, added_at) VALUES (?, ?, 'primary', ?, 1)", []any{item, id, fmt.Sprintf("1:%d", index)}},
				{"INSERT INTO media_object_fingerprint (media_object_id, audio_fp) VALUES (?, ?)", []any{id, library.EncodeFingerprint(fingerprint)}},
			} {
				if _, err := tx.ExecContext(ctx, statement.sql, statement.args...); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	groups, err := library.NewDuplicates(opened).Groups(t.Context(), 1, []int64{1}, 50, true)
	if err != nil || len(groups) != 1 || len(groups[0].Copies) != 2 {
		t.Fatalf("Groups = %+v, %v; want the one pair", groups, err)
	}
	if first, last := groups[0].Copies[0].Paths[0].RelPath, groups[0].Copies[1].Paths[0].RelPath; first != "0.flac" || last != "449.flac" {
		t.Errorf("paired %q with %q, want the first with the last", first, last)
	}
}
