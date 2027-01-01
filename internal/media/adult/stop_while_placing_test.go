package adult

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/journal/journaltest"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A scene stopped at any step of its import is placed, and reverted, like one never stopped.
func TestImport_StoppedWhilePlacing(t *testing.T) {
	const folder = "InventedPictures.20.05.14.Long.Summer.XXX.1080p.MP4-GRP"
	scene := stashbox.Scene{ID: "s1", Title: "Long Summer", ReleaseDate: "2020-05-14", Duration: 600}
	scene.Studio = &stashbox.Studio{ID: "st1", Name: "Invented Pictures"}
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: MediaType, Folder: folder, Placed: 2, PlacedByHand: 1,
		Files: map[string]string{folder + ".mp4": "the scene", folder + ".srt": "the subtitle"},
		Importer: func(_ testing.TB, world journaltest.World) batch.Importer {
			identity := library.NewIdentity(world.Store)
			service := Service{
				Servers: map[string]Server{ProviderStashDB: &fakeServer{scenes: []stashbox.Scene{scene}}}, Sources: []string{ProviderStashDB}, Clock: world.Clock,
				Series: library.NewSeries(world.Store), Reader: library.NewSeriesReader(world.Store), Desired: library.NewDesired(world.Store),
				Exclusions: library.NewExclusions(world.Store),
			}
			resolver := Resolver{Service: service, Categories: noCategories{}, DefaultProfileID: 1}
			return NewImporter(ImporterConfig{
				ImportDeps: works.ImportDeps{
					FS: world.FS, Physical: library.NewPhysical(world.Store), Series: service.Series, Reader: service.Reader, Identity: identity,
					Desired: service.Desired, Categories: noCategories{}, Clock: world.Clock, ExtraFiles: func(int64) []string { return []string{"srt"} },
					Placer: placer.New(placer.Config{
						FS: world.FS, Roots: journaltest.Roots{}, Affinity: journaltest.Affinity{}, Identity: identity, Clock: world.Clock, TransferLadder: world.Ladder,
					}),
				},
				Resolver: resolver, Matcher: Matcher{Resolver: resolver, FS: world.FS},
				Probe: func(context.Context, string) (mediatool.Measured, bool) {
					return mediatool.Measured{Duration: 10 * time.Minute, VideoCodec: "h264", AudioCodec: "aac"}, true
				},
			})
		},
	})
}
