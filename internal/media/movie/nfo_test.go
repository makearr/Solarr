package movie_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestNFOIDsReadsAReleaseFoldersOwnNFOOnlyWhenTheFolderHoldsOneFilm(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFake(time.Unix(0, 0)))
	const link = "https://www.imdb.com/title/tt0000123/"
	writeText(t, fsys, "release/grp-amber.nfo", link)
	writeText(t, fsys, "release/a1b2.mkv", "film")
	writeText(t, fsys, "release/a1b2-sample.mkv", "clip")
	writeText(t, fsys, "pile/notes.nfo", link)
	writeText(t, fsys, "pile/one.mkv", "film")
	writeText(t, fsys, "pile/two.mkv", "film")
	for path, want := range map[string]movie.IDs{"release/a1b2.mkv": {IMDb: "tt0000123"}, "pile/one.mkv": {}} {
		if got := movie.NFOIDs(fsys, scanRoot+"/"+path); got != want {
			t.Errorf("NFOIDs(%q) = %+v, want %+v", path, got, want)
		}
	}
}
