package importjob_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
)

// askedImporter keeps the batch it was asked to import.
type askedImporter struct {
	*leadingImporter
	asked *batch.Request
}

func (r askedImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	*r.asked = request
	return r.leadingImporter.ImportBatch(ctx, request)
}

// Files brought for a known item say so to their type, lend no meaning to their folder's name and ask no other type.
func TestJob_FilesOfAKnownItemAreNotGuessedAt(t *testing.T) {
	fx := newFixture(t, "Film.2001.mkv")
	writeFile(t, fx.fsys, filepath.Join(root, "Film.2001.mkv"), 400*1024)
	fits := fittingImporter{fits: map[string]float64{".mkv": 0.6}, floor: 300 * 1024}
	var asked batch.Request
	films := askedImporter{leadingImporter: &leadingImporter{fitting: fits}, asked: &asked}
	shows := &leadingImporter{fitting: fits, candidates: []model.Identification{candidate("2", 0.95, "")}}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9), Packs: library.NewPacks(fx.store),
		Importers: map[string]batch.Importer{"movie": films, "tv": shows}, Unassigned: "movie",
		Libraries: func() []importjob.Library {
			return []importjob.Library{{CategoryID: 1, MediaType: "movie", General: true}, {CategoryID: 2, MediaType: "tv", General: true}}
		},
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	category, item := int64(1), int64(7)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginPeer, CategoryID: &category, ItemID: &item}); err != nil {
		t.Fatal(err)
	}
	if asked.ItemID == nil || *asked.ItemID != item || !asked.Loose || asked.FolderName() != "" {
		t.Errorf("asked with item %v, loose %v", asked.ItemID, asked.Loose)
	}
	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("sessions = %+v, %v", done, err)
	}
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 {
		t.Fatalf("units = %+v, %v", units, err)
	}
	if read, err := library.UnitCandidates(units[0].CandidatesJSON); err != nil || len(read) != 0 {
		t.Errorf("candidates = %+v, %v; want none read by another type", read, err)
	}
}
