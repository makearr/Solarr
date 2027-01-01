package tv_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/journal/journaltest"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func stoppedSeason(_ testing.TB, world journaltest.World) batch.Importer {
	series := fixtureSkyhook()
	series.Runtime = 40
	for index := range series.Episodes {
		series.Episodes[index].Runtime = 40
	}
	service := tv.Service{
		Skyhook: searchSkyhook{series: series}, TVmaze: fakeTVmaze{err: tvmaze.ErrNotFound}, Series: library.NewSeries(world.Store),
		Exclusions: library.NewExclusions(world.Store), Desired: library.NewDesired(world.Store), Clock: world.Clock,
	}
	reader := library.NewSeriesReader(world.Store)
	return tv.NewImporter(tv.ImporterConfig{
		FS: world.FS, Roots: journaltest.Roots{}, Affinity: journaltest.Affinity{}, Physical: library.NewPhysical(world.Store),
		Series: service.Series, Reader: reader, Identity: library.NewIdentity(world.Store), Desired: service.Desired, Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: world.Clock, Logger: slog.New(slog.DiscardHandler), DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: world.Clock, TransferLadder: world.Ladder, ExtraFiles: func(int64) []string { return []string{"srt"} },
		Probe: func(context.Context, string) (mediatool.Measured, bool) {
			return mediatool.Measured{Duration: 40 * time.Minute, VideoCodec: "h264", AudioCodec: "aac"}, true
		},
	})
}

// A season stopped at any step of its import is placed, and reverted, like one never stopped.
func TestImport_ASeasonStoppedWhilePlacing(t *testing.T) {
	const first, second = "Example.Show.S01E01.1080p.WEB-DL.H.264-GRP", "Example.Show.S01E02.1080p.WEB-DL.H.264-GRP"
	journaltest.RunByJob(t, journaltest.Pipeline{
		MediaType: "tv", Folder: "Example.Show.S01.1080p.WEB-DL.H.264-GRP", Placed: 3, Importer: stoppedSeason,
		Files: map[string]string{first + ".mkv": "the first", second + ".mkv": "the second", first + ".srt": "the subtitle"},
	})
}

// An episode a person commits, stopped at any step, is placed, and reverted, like one never stopped.
func TestImport_AnEpisodeStoppedWhilePlacing(t *testing.T) {
	const name = "Example.Show.S01E01.1080p.WEB-DL.H.264-GRP"
	journaltest.RunByHand(t, journaltest.Pipeline{
		MediaType: "tv", Folder: name, Placed: 1, Importer: stoppedSeason, Files: map[string]string{name + ".mkv": "the episode"},
	})
}
