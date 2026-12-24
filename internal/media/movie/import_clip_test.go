package movie_test

import (
	"context"
	"path"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A clip under the size floor beside the film is not screened, placed or held against the download.
func TestImport_ASmallClipBesideTheFilmIsLeftAlone(t *testing.T) {
	const folder = "The.Example.Film.1999.1080p.BluRay-GRP"
	for name, length := range map[string]time.Duration{"a long clip": 40 * time.Minute, "a short clip": 40 * time.Second} {
		t.Run(name, func(t *testing.T) {
			var screened []string
			importer, fsys, write, _, _ := newImporterTuned(t, byTitle{movies: []tmdb.Movie{simpleMovie(603, "The Example Film", "1999-03-30")}}, 1<<40, noAcquisition{}, categories{}, func(config *movie.ImporterConfig) {
				config.Probe = func(_ context.Context, filePath string) (mediatool.Measured, bool) {
					screened = append(screened, path.Base(filePath))
					measured := mediatool.Measured{Duration: 2 * time.Hour, VideoCodec: "h264", AudioCodec: "aac"}
					if path.Base(filePath) == "interview.mkv" {
						measured.Duration = length
					}
					return measured, true
				}
			})
			clip := write(folder + "/interview.mkv")
			clip.Small = true
			result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{5},
				Units: []inspect.Unit{{Directory: folder, Media: []inspect.File{clip, write(folder + "/The.Example.Film.1999.1080p.BluRay-GRP.mkv")}}}})
			if err != nil {
				t.Fatal(err)
			}
			if d := result.Decisions[0]; d.Decision != library.UnitCommit || result.Placements[0] == nil || len(result.Placements[0].MediaObjectIDs) != 1 {
				t.Fatalf("decision = %+v, placement %+v; want the film placed by itself", d, result.Placements[0])
			}
			if _, err := fsys.Stat("/library/The Example Film (1999)/The Example Film (1999).mkv"); err != nil {
				t.Errorf("film not placed: %v", err)
			}
			for _, one := range screened {
				if one == "interview.mkv" {
					t.Errorf("screened = %v, want the clip never looked at", screened)
				}
			}
		})
	}
}
