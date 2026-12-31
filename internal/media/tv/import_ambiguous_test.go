package tv_test

import (
	"context"
	"errors"
	"path"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// twoOrderings lists a third season the aired order lacks, and disagrees with itself about its opener.
type twoOrderings struct{ fakeOrderings }

func (twoOrderings) Series(context.Context, int64) (tvdb.Series, error) {
	return tvdb.Series{SeasonTypes: []tvdb.SeasonType{{Name: "Alternate Order", Type: "alternate"}, {Name: "DVD Order", Type: "dvd"}}}, nil
}

func (twoOrderings) Episodes(_ context.Context, _ int64, order string) ([]tvdb.Episode, error) {
	switch order {
	case "alternate":
		return []tvdb.Episode{{ID: 2, SeasonNumber: 3, Number: 1}}, nil
	case "dvd":
		return []tvdb.Episode{{ID: 3, SeasonNumber: 3, Number: 1}}, nil
	}
	return nil, errors.New("not faked")
}

// A downloaded S03E01, a number only the other orders have and give to different episodes, waits with both as choices,
// and the one picked is the one placed.
func TestImportOfAnAmbiguousNumberWaitsWithBothEpisodes(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	reader := library.NewSeriesReader(opened)
	service.Reader, service.Orderings = reader, twoOrderings{}
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	const rel = "Example.Show.S03E01.GRP/Example.Show.S03E01.1080p.WEB-DL.H.264-GRP.mkv"
	for _, dir := range []string{path.Dir("/downloads/" + rel), "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file, err := fsys.Create("/downloads/" + rel)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("video"))
	_ = file.Close()
	free := int64(1 << 40)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
	})
	unit := inspect.Unit{Directory: "Example.Show.S03E01.GRP", Media: []inspect.File{{RelPath: rel, SizeBytes: 5, Class: inspect.ClassMedia}}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5}})
	if err != nil {
		t.Fatal(err)
	}
	got := result.Decisions[0]
	if got.Decision != library.UnitQueue || !strings.Contains(got.Reason, "S01E01") || !strings.Contains(got.Reason, "S01E02") {
		t.Fatalf("decision = %+v, want it held naming both episodes", got)
	}
	candidates, err := library.UnitCandidates(got.CandidatesJSON)
	if err != nil || len(candidates) != 2 || candidates[1].ExternalID == nil || candidates[1].ExternalID.ExternalID != "1234:1:2" {
		t.Fatalf("candidates = %+v, %v; want the two episodes", candidates, err)
	}
	var choices int
	for _, candidate := range candidates {
		for _, fact := range candidate.Evidence {
			if fact.Kind == model.EvidencePartChoice {
				choices++
			}
		}
	}
	if choices != 2 {
		t.Errorf("%d candidates marked as a choice of episodes, want 2", choices)
	}
	if got.WorkID == nil {
		t.Fatal("the held unit names no series to place into")
	}
	placement, err := importer.CommitHeld(t.Context(), batch.HeldRequest{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Unit: unit, WorkID: *got.WorkID,
		As: &batch.Named{Provider: tv.ProviderContinued, ExternalID: "1234:1:2"},
	})
	if err != nil || len(placement.MediaObjectIDs) != 1 {
		t.Fatalf("placement = %+v, %v", placement, err)
	}
	if _, err := fsys.Stat("/library/Example Show/Season 1/Example Show - S01E02 - Episode.mkv"); err != nil {
		t.Errorf("the picked episode was not the one placed: %v", err)
	}
}
