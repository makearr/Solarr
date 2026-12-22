package tv_test

import (
	"context"
	"path"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A file too short to be its episode is refused after the series was added for it: the series goes again, and the
// session's unit, written under real foreign keys, names nothing that is gone.
func TestImportOfATooShortEpisodeHoldsTheUnitAndNamesNoRemovedSeries(t *testing.T) {
	series := fixtureSkyhook()
	for index := range series.Episodes {
		series.Episodes[index].Runtime = 45
	}
	service, opened := newService(t, searchSkyhook{series: series}, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	const rel = "Example.Show.S01.GRP/Example.Show.S01E01.1080p.WEB-DL.H.264-GRP.mkv"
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
	reader := library.NewSeriesReader(opened)
	free := int64(1 << 40)
	importer := tv.NewImporter(tv.ImporterConfig{
		FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free}},
		Affinity: memoryAffinity{}, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader,
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened), Acquisitions: noAcquisition{},
		Resolver:   tv.Resolver{Service: service, Reader: reader, Clock: fake, DefaultProfileID: 1, Categories: categories{}},
		Categories: categories{}, Clock: fake,
		Probe: func(context.Context, string) (mediatool.Measured, bool) {
			return mediatool.Measured{Duration: 110 * time.Second, VideoCodec: "h264", AudioCodec: "aac"}, true
		},
	})
	sessions := library.NewImportSessions(opened)
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/downloads", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: "Example.Show.S01.GRP", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	unit := inspect.Unit{Directory: "Example.Show.S01.GRP", Media: []inspect.File{{RelPath: rel, SizeBytes: 5, Class: inspect.ClassMedia}}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: sessionID, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.SetUnitDecisions(t.Context(), sessionID, result.Decisions); err != nil {
		t.Fatalf("record the decision: %v", err)
	}
	got := result.Decisions[0]
	if got.Decision != library.UnitQueue || got.WorkID != nil || !result.NamedThenReleased(0) ||
		got.Reason != "tv: refused by the import rules: length does not fit: file 2 min, expected 45 min" || got.CandidatesJSON == "" {
		t.Fatalf("decision = %+v, want it held with its reading for the length, naming no series", got)
	}
	var works int
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work").Scan(&works); err != nil || works != 0 {
		t.Fatalf("works = %d, %v; want the added series gone", works, err)
	}
	candidates, err := library.UnitCandidates(got.CandidatesJSON)
	if err != nil || len(candidates) != 1 || candidates[0].ExternalID == nil {
		t.Fatalf("candidates = %+v, %v", candidates, err)
	}
	_, err = importer.CommitHeld(t.Context(), batch.HeldRequest{
		SessionID: sessionID, CategoryID: 3, SourcePath: "/downloads", Unit: unit,
		As: &batch.Named{Provider: candidates[0].ExternalID.Provider, ExternalID: candidates[0].ExternalID.ExternalID},
	})
	if err == nil {
		t.Fatal("CommitHeld placed a file too short to be the episode")
	}
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work").Scan(&works); err != nil || works != 0 {
		t.Fatalf("works after the pick = %d, %v; want none", works, err)
	}
}
