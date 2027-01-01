package movie_test

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/journal/journaltest"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func stoppedService(world journaltest.World) movie.Service {
	return movie.Service{
		TMDB: byTitle{movies: []tmdb.Movie{simpleMovie(603, "The Example Film", "1999-03-30")}}, Series: library.NewSeries(world.Store),
		Exclusions: library.NewExclusions(world.Store), Franchises: library.NewFranchises(world.Store), Reader: library.NewSeriesReader(world.Store), Desired: library.NewDesired(world.Store), Clock: world.Clock,
	}
}

func stoppedFilm(_ testing.TB, world journaltest.World) batch.Importer {
	identity, reader := library.NewIdentity(world.Store), library.NewSeriesReader(world.Store)
	service := stoppedService(world)
	resolver := movie.Resolver{Service: service, Reader: reader, DefaultProfileID: 1, Categories: categories{}}
	return movie.NewImporter(movie.ImporterConfig{
		FS: world.FS, Physical: library.NewPhysical(world.Store), Series: service.Series, Reader: reader, Identity: identity,
		Desired: service.Desired, Acquisitions: noAcquisition{}, Resolver: resolver, Matcher: movie.Matcher{Resolver: resolver, FS: world.FS, Clock: world.Clock},
		Placer: placer.New(placer.Config{FS: world.FS, Roots: journaltest.Roots{}, Affinity: journaltest.Affinity{}, Identity: identity, Clock: world.Clock, TransferLadder: world.Ladder}),
		Probe: func(context.Context, string) (mediatool.Measured, bool) {
			return mediatool.Measured{Duration: 2 * time.Hour, VideoCodec: "h264", AudioCodec: "aac"}, true
		},
		Categories: categories{}, Clock: world.Clock, ExtraFiles: func(int64) []string { return []string{"srt"} },
	})
}

const stoppedRelease = "The.Example.Film.1999.1080p.BluRay.x264-GRP"

// A film stopped at any step of its import is placed, and reverted, like one never stopped.
func TestImport_StoppedWhilePlacing(t *testing.T) {
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: "movie", Folder: stoppedRelease, Placed: 2, PlacedByHand: 1, Importer: stoppedFilm,
		Files: map[string]string{stoppedRelease + ".mkv": "the film", stoppedRelease + ".srt": "the subtitle"},
	})
}

// A film that was wanted before the stopped import is wanted again after it.
func TestImport_AWantedFilmStoppedWhilePlacing(t *testing.T) {
	journaltest.RunByJob(t, journaltest.Pipeline{
		MediaType: "movie", Folder: stoppedRelease, Placed: 1, Importer: stoppedFilm, Files: map[string]string{stoppedRelease + ".mkv": "the film"},
		Prepare: func(t testing.TB, world journaltest.World) {
			if _, err := stoppedService(world).Add(t.Context(), movie.AddRequest{
				IDs: movie.IDs{TMDB: 603}, CategoryID: journaltest.CategoryID, ProfileID: 1, Monitor: movie.MonitorMovieOnly,
			}); err != nil {
				t.Fatal(err)
			}
		},
	})
}
