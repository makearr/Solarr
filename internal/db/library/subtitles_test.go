package library_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestSubtitles_ATracksReplacedWholeAndListedWithTheFileOfItsWork(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Invented Film', 'invented film', 1, 1)`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (31, 100, 'a', 1), (32, 200, 'b', 1)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (31, 7, 'one.mkv', 'copy', 1, 1), (32, 7, 'two.mkv', 'copy', 1, 1)`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 31, 1), (1, 32, 1)`,
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	subtitles := library.NewSubtitles(opened)
	first := []library.SubtitleTrack{{Language: "en", Format: "subrip"}, {Sidecar: true, FileName: "one.de.forced.srt", Language: "de", Forced: true, Format: "srt"}}
	if err := subtitles.ReplaceTracks(t.Context(), 31, []library.SubtitleTrack{{Language: "fr"}}); err != nil {
		t.Fatal(err)
	}
	if err := subtitles.ReplaceTracks(t.Context(), 31, first); err != nil {
		t.Fatal(err)
	}
	got, err := subtitles.ForWork(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []library.SubtitleFile{
		{MediaObjectID: 31, RootFolderID: 7, RelPath: "one.mkv", Tracks: first},
		{MediaObjectID: 32, RootFolderID: 7, RelPath: "two.mkv"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files = %+v\nwant %+v", got, want)
	}
	for range 2 {
		if err := subtitles.Block(t.Context(), 31, "opensubtitles", "99", 5); err != nil {
			t.Fatal(err)
		}
	}
	blocked, err := subtitles.Blocked(t.Context(), 31)
	if err != nil || !reflect.DeepEqual(blocked, map[string]bool{"opensubtitles/99": true}) {
		t.Errorf("blocked = %v, %v", blocked, err)
	}
}
