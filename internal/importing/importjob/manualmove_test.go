package importjob_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A unit whose best reading is another type's is refused by name, and confirms once it is moved to a library that reads it.
func TestManualCommitter_AUnitReadAsAnotherTypeIsMovedThenConfirmed(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	for _, name := range []string{"01.flac", "02.flac"} {
		fx.tool.byPath[filepath.Join(root, "Artist/Album", name)] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	}
	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("List: %v, %+v", err, done)
	}
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 {
		t.Fatalf("units = %+v, %v", units, err)
	}
	reading := library.CandidatesJSON([]model.Identification{{
		Strategy: model.EvidenceOtherType, Confidence: 0.9,
		Evidence: []model.MatchEvidence{{Kind: "parse", Detail: "Read Aloud"}, {Kind: model.EvidenceOtherType, Detail: "audiobook"}},
	}})
	if err := sessions.SetUnitDecisions(t.Context(), done[0].ID, []library.UnitDecision{
		{UnitID: units[0].ID, Decision: library.UnitQueue, Confidence: 0.9, CandidatesJSON: reading},
	}); err != nil {
		t.Fatal(err)
	}
	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)

	_, err = manual.CommitHeld(t.Context(), units[0].ID)
	var other importjob.OtherTypeReading
	if !errors.As(err, &other) || other != (importjob.OtherTypeReading{MediaType: "audiobook", Title: "Read Aloud"}) ||
		!errors.Is(err, importjob.ErrNoCandidate) {
		t.Fatalf("err = %v, want the other type's reading named", err)
	}

	const target = int64(9)
	if err := manual.MoveUnit(t.Context(), units[0].ID, target); err != nil {
		t.Fatalf("MoveUnit: %v", err)
	}
	moved, err := sessions.GetUnit(t.Context(), units[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Decision != library.UnitQueue || moved.CategoryID == nil || *moved.CategoryID != target || moved.WorkID != nil || len(committer.calls) != 0 {
		t.Fatalf("unit = %+v, calls %d; want it held in the target library and nothing placed", moved, len(committer.calls))
	}
	if _, err := manual.CommitHeld(t.Context(), units[0].ID); err != nil {
		t.Fatalf("CommitHeld after the move: %v", err)
	}
	if call := committer.calls[0]; call.categoryID != target || call.externalID != releaseGroupMBID {
		t.Errorf("call = %+v, want the target library's own reading placed there", call)
	}
	if err := manual.MoveUnit(t.Context(), units[0].ID, catID); !errors.Is(err, importjob.ErrUnitNotQueued) {
		t.Errorf("moving a placed unit: %v, want ErrUnitNotQueued", err)
	}
}

// A moved unit whose new reading names no provider id has nothing to commit anyway, and confirms under "Identify as".
func TestManualCommitter_AMovedUnitWithNoProviderIDConfirmsUnderIdentifyAs(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("List: %v, %+v", err, done)
	}
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 {
		t.Fatalf("units = %+v, %v", units, err)
	}
	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)
	const target = int64(9)
	if err := manual.MoveUnit(t.Context(), units[0].ID, target); err != nil {
		t.Fatalf("MoveUnit: %v", err)
	}
	if _, err := manual.CommitHeld(t.Context(), units[0].ID); !errors.Is(err, importjob.ErrNoCandidate) {
		t.Fatalf("CommitHeld: %v, want ErrNoCandidate", err)
	}
	if _, err := manual.CommitHeldAs(t.Context(), units[0].ID, "musicbrainz:release-group", releaseGroupMBID); err != nil {
		t.Fatalf("CommitHeldAs: %v", err)
	}
	if len(committer.calls) != 1 || committer.calls[0].categoryID != target || committer.calls[0].externalID != releaseGroupMBID {
		t.Errorf("calls = %+v, want the named album placed in the target library", committer.calls)
	}
}
