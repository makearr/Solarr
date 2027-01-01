package placer_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestExtrasFollowTheirVideoOutOfASubsFolder(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for _, rel := range []string{"/in/Rel/Show.S01E01.eng.srt", "/in/Rel/Subs/Show.S01E01.German.forced.srt", "/in/Rel/Subs/Other.srt"} {
		if err := fsys.MkdirAll(rel[:len(rel)-len(baseOf(rel))-1], 0o755); err != nil {
			t.Fatal(err)
		}
		w, err := fsys.Create(rel)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
		_ = w.Close()
	}
	if err := fsys.MkdirAll("/lib/Show/Season 1", 0o755); err != nil {
		t.Fatal(err)
	}
	p := placer.New(placer.Config{FS: fsys})
	others := []inspect.File{
		{RelPath: "Rel/Show.S01E01.eng.srt", SizeBytes: 1},
		{RelPath: "Rel/Subs/Show.S01E01.German.forced.srt", SizeBytes: 1},
		{RelPath: "Rel/Subs/Other.srt", SizeBytes: 1},
	}
	owners := []placer.Owner{{SourceRel: "Rel/Show.S01E01.mkv", DestRel: "Show/Season 1/Show - S01E01.mkv"}}
	got, _ := p.Extras(t.Context(), placer.ExtraFiles{Extensions: []string{"srt"}}, "/in", settings.RootFolder{ID: 7, Path: "/lib"}, others, owners, []mover.PlaceMethod{mover.PlaceCopy})
	want := []library.UnitExtra{
		{RootFolderID: 7, RelPath: "Show/Season 1/Show - S01E01.en.srt"},
		{RootFolderID: 7, RelPath: "Show/Season 1/Show - S01E01.de.forced.srt"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extras = %+v, want %+v", got, want)
	}
}

func baseOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}

func TestExtrasCarryALanguageNamedSubsFileOfASingleVideo(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for _, dir := range []string{"/in/Film/Subs", "/lib/Film (2001)"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w, err := fsys.Create("/in/Film/Subs/English.srt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("x"))
	_ = w.Close()
	p := placer.New(placer.Config{FS: fsys})
	others := []inspect.File{{RelPath: "Film/Subs/English.srt", SizeBytes: 1}}
	owners := []placer.Owner{{SourceRel: "Film/Film.mkv", DestRel: "Film (2001)/Film (2001).mkv"}}
	got, _ := p.Extras(t.Context(), placer.ExtraFiles{Extensions: []string{"srt"}}, "/in", settings.RootFolder{ID: 7, Path: "/lib"}, others, owners, []mover.PlaceMethod{mover.PlaceCopy})
	want := []library.UnitExtra{{RootFolderID: 7, RelPath: "Film (2001)/Film (2001).en.srt"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extras = %+v, want %+v", got, want)
	}
	if err := fsys.Remove("/lib/Film (2001)/Film (2001).en.srt"); err != nil {
		t.Fatal(err)
	}
	two := append(slices.Clone(owners), placer.Owner{SourceRel: "Film/Film2.mkv", DestRel: "Film (2001)/Film2.mkv"})
	if got, _ := p.Extras(t.Context(), placer.ExtraFiles{Extensions: []string{"srt"}}, "/in", settings.RootFolder{ID: 7, Path: "/lib"}, others, two, []mover.PlaceMethod{mover.PlaceCopy}); len(got) != 0 {
		t.Fatalf("with two videos the subtitle belongs to neither: %+v", got)
	}
}

// An album's lyrics follow their track whatever the case of their name, and with Folder its cue sheet goes to the album's
// folder; what is already there is said, not overwritten.
func TestExtras_FolderFilesGoBesideTheirTracks(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for _, abs := range []string{"/in/Rel/01 Song.LRC", "/in/Rel/Album.cue", "/in/Rel/rip.log", "/lib/Artist/Album/rip.log"} {
		if err := fsys.MkdirAll(abs[:len(abs)-len(baseOf(abs))-1], 0o755); err != nil {
			t.Fatal(err)
		}
		w, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
		_ = w.Close()
	}
	p := placer.New(placer.Config{FS: fsys})
	others := []inspect.File{{RelPath: "Rel/01 Song.LRC", SizeBytes: 1}, {RelPath: "Rel/Album.cue", SizeBytes: 1}, {RelPath: "Rel/rip.log", SizeBytes: 1}}
	owners := []placer.Owner{{SourceRel: "Rel/01 Song.flac", DestRel: "Artist/Album/01 - Song.flac"}}
	wanted := placer.ExtraFiles{Extensions: []string{"lrc", "cue", "log"}, Folder: true}
	got, skipped := p.Extras(t.Context(), wanted, "/in", settings.RootFolder{ID: 7, Path: "/lib"}, others, owners, []mover.PlaceMethod{mover.PlaceCopy})
	want := []library.UnitExtra{{RootFolderID: 7, RelPath: "Artist/Album/01 - Song.lrc"}, {RootFolderID: 7, RelPath: "Artist/Album/Album.cue"}}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(skipped, []string{"Rel/rip.log: Artist/Album/rip.log already exists"}) {
		t.Errorf("extras = %+v skipped %q, want %+v and the existing log", got, skipped, want)
	}
	wanted.Folder = false
	if got, _ := p.Extras(t.Context(), wanted, "/in", settings.RootFolder{ID: 8, Path: "/lib2"}, others, owners, []mover.PlaceMethod{mover.PlaceCopy}); len(got) != 1 {
		t.Errorf("without Folder extras = %+v, want only the lyrics", got)
	}
}

// A release numbers its subtitles by track, in "Subs" or in a folder per episode there.
func TestExtrasCarrySubtitlesNumberedByTrack(t *testing.T) {
	film := []placer.Owner{{SourceRel: "Film/Film.mkv", DestRel: "Film (2001)/Film (2001).mkv"}}
	episodes := []placer.Owner{
		{SourceRel: "Show/Show.S01E01.mkv", DestRel: "Show/S01E01.mkv"},
		{SourceRel: "Show/Show.S01E01E02.mkv", DestRel: "Show/S01E01E02.mkv"},
	}
	for name, tc := range map[string]struct {
		owners []placer.Owner
		file   string
		want   string
	}{
		"film":                         {film, "Film/Subs/2_English.srt", "Film (2001)/Film (2001).en.srt"},
		"film, two words":              {film, "Film/Subs/3_English_SDH.srt", "Film (2001)/Film (2001).en.sdh.srt"},
		"a number alone":               {film, "Film/Subs/2_.srt", ""},
		"not a language":               {film, "Film/Subs/2_Commentary.srt", ""},
		"beside the film":              {film, "Film/2_English.srt", ""},
		"an episode's folder":          {episodes, "Show/Subs/Show.S01E01/2_English.srt", "Show/S01E01.en.srt"},
		"the longer episode's folder":  {episodes, "Show/Subs/Show.S01E01E02/2_English.srt", "Show/S01E01E02.en.srt"},
		"a folder of no episode":       {episodes, "Show/Subs/Show.S01E03/2_English.srt", ""},
		"two episodes, no folder":      {episodes, "Show/Subs/2_English.srt", ""},
		"a film's folder of that name": {film, "Film/Subs/Film/2_English.srt", "Film (2001)/Film (2001).en.srt"},
	} {
		fsys := fsx.NewMem(clock.NewFakeAtEpoch())
		for _, dir := range []string{"/in/" + tc.file[:len(tc.file)-len(baseOf(tc.file))-1], "/lib/Film (2001)", "/lib/Show"} {
			if err := fsys.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		w, err := fsys.Create("/in/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
		_ = w.Close()
		p := placer.New(placer.Config{FS: fsys})
		got, _ := p.Extras(t.Context(), placer.ExtraFiles{Extensions: []string{"srt"}}, "/in", settings.RootFolder{ID: 7, Path: "/lib"},
			[]inspect.File{{RelPath: tc.file, SizeBytes: 1}}, tc.owners, []mover.PlaceMethod{mover.PlaceCopy})
		var want []library.UnitExtra
		if tc.want != "" {
			want = []library.UnitExtra{{RootFolderID: 7, RelPath: tc.want}}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: extras = %+v, want %+v", name, got, want)
		}
	}
}
