package inspect_test

import (
	"path"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestRun_ALooseVideoTakesItsSubtitlesAndExtras(t *testing.T) {
	for _, c := range []struct {
		name  string
		files []string
		want  map[string][]string
	}{
		{"alone", []string{"Harbor.mkv", "english.srt", "cover.jpg", "Subs/Harbor.de.srt"},
			map[string][]string{"Harbor.mkv": {"Subs/Harbor.de.srt", "cover.jpg", "english.srt"}}},
		{"two videos", []string{"Harbor.mkv", "Harbor.en.srt", "Quay.mkv", "cover.jpg"},
			map[string][]string{"Harbor.mkv": {"Harbor.en.srt"}, "Quay.mkv": nil}},
		{"beside releases of their own", []string{"Harbor.mkv", "Harbor.en.srt", "notes.txt", "Other Release/Quay.mkv"},
			map[string][]string{"Harbor.mkv": {"Harbor.en.srt"}, "Other Release/Quay.mkv": nil}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fsys := fsx.NewMem(clock.NewFakeAtEpoch())
			for _, name := range c.files {
				full := path.Join("/in", name)
				if err := fsys.MkdirAll(path.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				file, err := fsys.Create(full)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := file.Write(make([]byte, 200*1024)); err != nil {
					t.Fatal(err)
				}
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			session, err := inspect.Run(t.Context(), fsys, "/in", inspect.Options{MediaSizeFloorBytes: 100 * 1024})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string][]string{}
			for _, unit := range session.Units {
				var others []string
				for _, other := range unit.Other {
					others = append(others, other.RelPath)
				}
				slices.Sort(others)
				got[unit.Media[0].RelPath] = others
			}
			if len(got) != len(c.want) {
				t.Fatalf("units = %v", got)
			}
			for video, want := range c.want {
				if !slices.Equal(got[video], want) {
					t.Errorf("%s takes %q, want %q", video, got[video], want)
				}
			}
		})
	}
}
