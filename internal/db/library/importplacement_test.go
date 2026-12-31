package library_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

// A stop between a unit's decision and its placement would read as "still to place" for files already in the library.
func TestImportSessions_ADecisionAndItsPlacementAreOneWrite(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()
	id, err := sessions.Create(ctx, library.NewSession{SourcePath: "/downloads/one", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	units, err := sessions.AddUnits(ctx, id, []library.NewUnit{{RelPath: "Album", Shape: library.UnitSet, FileCount: 1, Bytes: 1, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatalf("AddUnits: %v", err)
	}

	// The placement names a file that does not exist, so its half of the write fails.
	err = sessions.SetUnitDecisions(ctx, id, []library.UnitDecision{{
		UnitID: units[0], Decision: library.UnitCommit, Confidence: 1,
		Placed: &library.Placement{WorkID: 1, MediaObjectIDs: []int64{999}},
	}})
	if err == nil {
		t.Fatal("SetUnitDecisions: the failed placement was not reported")
	}

	unit, err := sessions.ListUnits(ctx, id)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if unit[0].Decision == library.UnitCommit {
		t.Errorf("decision = %s, want the decision rolled back with the placement", unit[0].Decision)
	}
}
