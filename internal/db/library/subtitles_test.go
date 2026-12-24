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
	// A probe that re-reads the sidecars keeps the offset measured for one.
	offset := int64(-2400)
	if err := subtitles.ReplaceTracks(t.Context(), 31, []library.SubtitleTrack{{Sidecar: true, FileName: "one.de.forced.srt", Language: "de", Format: "srt", SyncOffsetMs: &offset}}); err != nil {
		t.Fatal(err)
	}
	if err := subtitles.ReplaceTracks(t.Context(), 31, []library.SubtitleTrack{{Sidecar: true, FileName: "one.de.forced.srt", Language: "de", Format: "srt"}, {Sidecar: true, FileName: "one.fr.srt", Language: "fr", Format: "srt"}}); err != nil {
		t.Fatal(err)
	}
	again, err := subtitles.ForWork(t.Context(), 1)
	if err != nil || again[0].Tracks[0].SyncOffsetMs == nil || *again[0].Tracks[0].SyncOffsetMs != -2400 || again[0].Tracks[1].SyncOffsetMs != nil {
		t.Errorf("offsets after a re-read = %+v, %v", again[0].Tracks, err)
	}
	// The provider and score of a downloaded sidecar survive a re-read too; a person's own file stays without one.
	if err := subtitles.ReplaceTracks(t.Context(), 31, []library.SubtitleTrack{{Sidecar: true, FileName: "one.fr.srt", Language: "fr", Format: "srt", Provider: "invented", Score: 72}}); err != nil {
		t.Fatal(err)
	}
	if err := subtitles.ReplaceTracks(t.Context(), 31, []library.SubtitleTrack{{Sidecar: true, FileName: "one.fr.srt", Language: "fr", Format: "srt"}, {Sidecar: true, FileName: "one.es.srt", Language: "es", Format: "srt"}}); err != nil {
		t.Fatal(err)
	}
	marked, err := subtitles.ForWork(t.Context(), 1)
	if err != nil || marked[0].Tracks[0].Provider != "invented" || marked[0].Tracks[0].Score != 72 || marked[0].Tracks[1].Provider != "" {
		t.Errorf("marks after a re-read = %+v, %v", marked[0].Tracks, err)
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

func TestSubtitles_VideoFilesPagesProbedVideosOfTheRootsWithTheirTracks(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Invented Film', 'invented film', 1, 1)`,
		`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('imdb', 'tt0012345', 1, 1), ('tmdb:movie', '603', 1, 1)`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at, height) VALUES (31, 100, 'a', 1, 1080), (32, 200, 'b', 1, 720), (33, 300, 'c', 1, 0), (34, 400, 'd', 1, 1080)`,
		`INSERT INTO media_probe (media_object_id, probe_version, probed_at) VALUES (31, 4, 1), (32, 4, 1), (33, 4, 1), (34, 3, 1)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (31, 7, 'one.mkv', 'copy', 1, 1), (32, 8, 'two.mkv', 'copy', 1, 1), (33, 7, 'three.mp3', 'copy', 1, 1), (34, 7, 'four.mkv', 'copy', 1, 1)`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 31, 1), (1, 32, 1), (1, 33, 1), (1, 34, 1)`,
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	subtitles := library.NewSubtitles(opened)
	if err := subtitles.ReplaceTracks(t.Context(), 31, []library.SubtitleTrack{{Language: "en", Format: "subrip"}}); err != nil {
		t.Fatal(err)
	}
	got, err := subtitles.VideoFiles(t.Context(), []int64{7}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []library.VideoFile{{MediaObjectID: 31, WorkID: 1, Title: "Invented Film", IMDb: 12345, TMDb: 603, RootFolderID: 7, RelPath: "one.mkv", Tracks: []library.SubtitleTrack{{Language: "en", Format: "subrip"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files = %+v, want only the probed picture under root 7: %+v", got, want)
	}
	one, err := subtitles.VideoFile(t.Context(), 31)
	if err != nil || one.IMDb != 12345 || one.TMDb != 603 || one.RelPath != "one.mkv" {
		t.Errorf("VideoFile = %+v, %v", one, err)
	}
	if after, _ := subtitles.VideoFiles(t.Context(), []int64{7, 8}, 31, 10); len(after) != 1 || after[0].MediaObjectID != 32 {
		t.Errorf("after the cursor = %+v, want file 32 only", after)
	}
}

func TestSubtitles_MissingCountersAreReplacedAsASetPerLibrary(t *testing.T) {
	opened, _ := newLibrary(t)
	subtitles := library.NewSubtitles(opened)
	counters := library.NewCounters(opened)
	if err := subtitles.RecordMissing(t.Context(), 4, 10, map[string]int64{"en": 3, "de.forced": 1}); err != nil {
		t.Fatal(err)
	}
	if err := subtitles.RecordMissing(t.Context(), 4, 11, map[string]int64{"en": 2}); err != nil {
		t.Fatal(err)
	}
	got, err := counters.Counters(t.Context(), "category:4")
	want := map[string]int64{"subtitles_missing.en": 2}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("counters = %v, %v; want %v", got, err, want)
	}
}

// A file name says what the probe measured and only the embedded subtitles: a sidecar that arrives later must not rename the file.
func TestNameFacts_AreTheMeasuredOnesWithoutTheSidecars(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO media_attributes (id, attr_hash, resolution, video_codec, audio_codec, audio_channels, languages, subtitles) VALUES (5, 'h', '1080p', 'h265', 'eac3', '5.1', '["en","de"]', '["fr","es"]')`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at, measured_attributes_id) VALUES (31, 100, 'a', 1, 5), (32, 200, 'b', 1, NULL)`,
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := library.NewSubtitles(opened).ReplaceTracks(t.Context(), 31, []library.SubtitleTrack{{Language: "fr"}, {}, {Sidecar: true, FileName: "one.es.srt", Language: "es"}}); err != nil {
		t.Fatal(err)
	}
	got, err := library.NewSeriesReader(opened).NameFacts(t.Context(), []int64{31, 32})
	want := map[int64]library.NameFacts{31: {
		Resolution: "1080p", VideoCodec: "h265", AudioCodec: "eac3", AudioChannels: "5.1", AudioLanguages: []string{"en", "de"}, SubtitleLanguages: []string{"fr"},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("facts = %+v, %v\nwant %+v", got, err, want)
	}
}
