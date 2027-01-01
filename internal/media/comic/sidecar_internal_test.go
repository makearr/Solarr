package comic

import (
	"io"
	"path"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/identify/comicinfo"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestTheFoldersSeriesFilesNameTheSeries(t *testing.T) {
	named := &comicinfo.Series{Name: "Night Harbor", ComicVineID: "7"}
	for name, c := range map[string]struct {
		rel    string
		beside *comicinfo.Series
		series string
		want   string
	}{
		"series.json":                   {"Night Harbor/001.cbz", named, "Night Harbor", "7"},
		"series.json of another series": {"Mixed/Rocket Garden 001.cbz", named, "Rocket Garden", ""},
		"cvinfo":                        {"Night Harbor (2019)/001.cbz", &comicinfo.Series{ComicVineID: "8"}, "Night Harbor", "8"},
		"folder tag":                    {"Night Harbor (2019) [cv-9]/001.cbz", nil, "Night Harbor", "9"},
		"a file's tag is an issue's":    {"Night Harbor/Night Harbor 001 [cv-9].cbz", nil, "Night Harbor", ""},
	} {
		if got := folderSeriesID(c.rel, c.beside, c.series); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestSeriesFilesBesideAnArchiveAreRead(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	writeSidecar(t, fsys, "/lib/a/series.json", `{"metadata":{"name":"Night Harbor","comicid":7}}`)
	writeSidecar(t, fsys, "/lib/b/cvinfo", "https://comicvine.gamespot.com/night-harbor/4050-8/\n")
	writeSidecar(t, fsys, "/lib/c/other.txt", "x")
	for dir, want := range map[string]string{"/lib/a": "7", "/lib/b": "8", "/lib/c": ""} {
		got := folderSeries(fsys, dir)
		if want == "" && got != nil || want != "" && (got == nil || got.ComicVineID != want) {
			t.Errorf("%s: %+v, want id %q", dir, got, want)
		}
	}
}

func writeSidecar(t *testing.T, fsys *fsx.Mem, absolute, content string) {
	t.Helper()
	if err := fsys.MkdirAll(path.Dir(absolute), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := fsys.Create(absolute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, content); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestComicInfoFormatAndLocalizedNameAreRead(t *testing.T) {
	info, err := comicinfo.ParseComicInfo([]byte("<ComicInfo><Series>Night Harbor</Series><LocalizedSeries>Nachthafen</LocalizedSeries><Number>1</Number><Format>Annual</Format></ComicInfo>"))
	if err != nil {
		t.Fatal(err)
	}
	if claim := claimOfInfo(info); claim.Format != "annual" {
		t.Errorf("format = %q", claim.Format)
	}
	if ev := EvidenceOf(&info); ev.Localized != "Nachthafen" {
		t.Errorf("localized = %q", ev.Localized)
	}
	facts := ReleaseFacts(parsecomic.Parse("Night Harbor 003 (French)"), indexer.RawItem{}, "")
	if !slices.Equal(facts.File.AudioLanguages, []string{"fr"}) {
		t.Errorf("languages = %v", facts.File.AudioLanguages)
	}
}
