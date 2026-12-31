package librarycheck_test

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/service/librarycheck"
)

func TestFix_AcceptsASwitchedFileAndUndoesIt(t *testing.T) {
	f := newFixture(t)
	var moved []string
	f.engine.Place = func(_ context.Context, _, _ int64, ids []findings.ID) error {
		moved = append(moved, ids[0].ExternalID)
		return nil
	}
	err := f.engine.Findings.Record(t.Context(), []findings.Observation{{
		Check: findings.WorkSwitched, Kind: findings.SubjectFile, SubjectID: f.object, RootFolderID: rootID, Label: relPath, Failing: true,
		Evidence: []findings.Fact{findings.IDFact(findings.FactNewID, "p", "new"), findings.IDFact(findings.FactOldID, "p", "old")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	listed := func(state findings.State) []library.Finding {
		found, err := f.engine.Findings.List(t.Context(), library.FindingFilter{State: state, Checks: []findings.Key{findings.WorkSwitched}, RootFolderIDs: []int64{rootID}}, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	outcome, err := f.engine.Fix(t.Context(), "accept", librarycheck.Selection{IDs: []int64{listed(findings.Open)[0].ID}}, func(int) {})
	if err != nil || outcome.Done != 1 || len(listed(findings.Fixed)) != 1 {
		t.Fatalf("accept = %+v, %v", outcome, err)
	}
	outcome, err = f.engine.Undo(t.Context(), "", listed(findings.Fixed)[0].ID)
	if err != nil || outcome.Done != 1 || len(listed(findings.Dismissed)) != 1 {
		t.Fatalf("undo = %+v, %v", outcome, err)
	}
	if len(moved) != 2 || moved[0] != "new" || moved[1] != "old" {
		t.Errorf("moved to %v", moved)
	}
}
