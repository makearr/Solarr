package tv

import (
	"testing"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestUnitFolderNamesTheSeriesFromTheRightPlace(t *testing.T) {
	importer := Importer{config: ImporterConfig{Clock: clock.NewFakeAtEpoch()}}
	episode := func(rel string) []inspect.File { return []inspect.File{{RelPath: rel}} }
	cases := []struct {
		name   string
		source string
		unit   inspect.Unit
		want   string
	}{
		{"season folder uses the series folder above it", "/downloads/incoming", inspect.Unit{Directory: "Example Show/Season 2", Media: episode("Example Show/Season 2/a.mkv")}, "Example Show"},
		{"a season folder at the top uses the download folder", "/downloads/Example Show", inspect.Unit{Directory: "Season 2", Media: episode("Season 2/a.mkv")}, "Example Show"},
		{"an album-style folder is its own name", "/downloads/incoming", inspect.Unit{Directory: "Example Show S01", Media: episode("Example Show S01/a.mkv")}, "Example Show S01"},
		{"a loose episode in a plain folder is named by its file", "/downloads/incoming", inspect.Unit{Media: episode("Example.Show.S02E03.1080p.WEB.h264-GRP.mkv")}, ""},
		{"a loose file in a release-named folder keeps the folder", "/downloads/Example.Show.S02.1080p.WEB.h264-GRP", inspect.Unit{Media: episode("e03.mkv")}, "Example.Show.S02.1080p.WEB.h264-GRP"},
		{"a loose file that names no series keeps the folder", "/downloads/Example Show", inspect.Unit{Media: episode("03 - Title.mkv")}, "Example Show"},
	}
	for _, c := range cases {
		if got := importer.unitFolder(c.source, c.unit); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
