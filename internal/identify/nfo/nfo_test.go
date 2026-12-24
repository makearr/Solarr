package nfo_test

import (
	"io"
	"testing"

	"github.com/makearr/Solarr/internal/identify/nfo"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestReadTakesTheIDsOfEveryFormToolsWrite(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for name, one := range map[string]struct {
		text string
		kind string
		want nfo.IDs
	}{
		"current":  {`<tvshow><uniqueid type="tvdb" default="true">111</uniqueid><uniqueid type="imdb">tt222</uniqueid></tvshow>`, "tv", nfo.IDs{TVDB: 111, IMDb: "tt222"}},
		"legacy":   {`<movie><tmdbid>333</tmdbid><id>tt444</id></movie>`, "movie", nfo.IDs{TMDB: 333, IMDb: "tt444"}},
		"charset":  {"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><tvshow><title>Caf\xe9</title><tvdbid>555</tvdbid></tvshow>", "tv", nfo.IDs{TVDB: 555}},
		"windows":  {"<?xml version=\"1.0\" encoding=\"windows-1252\"?><movie><title>\x93x\x94</title><tmdbid>556</tmdbid></movie>", "movie", nfo.IDs{TMDB: 556}},
		"link":     {"https://www.themoviedb.org/tv/666-a-name\n", "tv", nfo.IDs{TMDB: 666}},
		"old link": {"https://thetvdb.com/?tab=series&id=777\n", "tv", nfo.IDs{TVDB: 777}},
		"after":    {"<tvshow><title>A</title></tvshow>\nhttps://www.imdb.com/title/tt888/", "tv", nfo.IDs{IMDb: "tt888"}},
		"other":    {"https://www.themoviedb.org/tv/999\n", "movie", nfo.IDs{}},
		"nothing":  {"RELEASE NOTES 1080p", "movie", nfo.IDs{}},
		"overflow": {`<movie><tmdbid>99999999999999999999</tmdbid></movie>`, "movie", nfo.IDs{}},
	} {
		file, err := fsys.Create("/" + name + ".nfo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, one.text); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if got := nfo.Read(fsys, "/"+name+".nfo", one.kind); got != one.want {
			t.Errorf("%s: %+v, want %+v", name, got, one.want)
		}
	}
	if got := nfo.Read(fsys, "/missing.nfo", "movie"); got != (nfo.IDs{}) {
		t.Errorf("missing: %+v", got)
	}
}
