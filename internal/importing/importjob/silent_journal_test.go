package importjob_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
)

// placingImporter is silentImporter that puts a file into the library once its source answers, and then ends with fails.
type placingImporter struct {
	*silentImporter
	fx    *fixture
	fails error
}

func (p placingImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	if p.until.IsZero() {
		if _, err := mover.PlaceOneOnDisk(ctx, p.fx.fsys, root+"/Artist/Album/01.flac", "/library/01.flac", 200*1024, []mover.PlaceMethod{mover.PlaceCopy}); err != nil {
			return batch.Result{}, err
		}
		if p.fails != nil {
			return batch.Result{}, p.fails
		}
	}
	return p.silentImporter.ImportBatch(ctx, request)
}

// Matching held units again journals what it places: kept once its decision is recorded, taken back when it fails first.
func TestRetryJob_JournalsWhatItPlaces(t *testing.T) {
	for name, fails := range map[string]error{"recorded": nil, "failed before": errors.New("the catalogue went away")} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t, "Artist/Album/01.flac")
			silent := &silentImporter{Importer: musicImporters(fx.tool, nil, nil)["music"], until: fx.clock.Now().Add(time.Hour)}
			placings := library.NewPlacings(fx.store)
			job := importjob.NewJob(importjob.Config{
				FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.90), Importers: map[string]batch.Importer{"music": placingImporter{silent, fx, fails}},
				Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
				Journal: journal.New(journal.Config{
					FS: fx.fsys, Placings: placings, Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
					Roots: func() []journal.Root { return nil }, Reachable: func(context.Context, int64) bool { return true },
				}),
			})
			category := int64(9)
			if err := fx.run(t, job, importjob.Payload{SourcePath: root, CategoryID: &category, Origin: library.ImportOriginManual}); err != nil {
				t.Fatal(err)
			}
			silent.until = time.Time{}
			fx.clock.Advance(2 * time.Hour)
			if err := importjob.NewRetryJob(fx.sessions(), manualCommitter(fx, nil), nil).WithMatching(job).Run(t.Context(), jobs.Job{}); err != nil {
				t.Fatal(err)
			}
			files, _, err := placings.List(t.Context())
			if err != nil || len(files) != 0 {
				t.Errorf("journal = %+v, %v; want it ended", files, err)
			}
			if _, err := fx.fsys.Stat("/library/01.flac"); (err == nil) != (fails == nil) {
				t.Errorf("the placed file: %v", err)
			}
		})
	}
}
