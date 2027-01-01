package importjob_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// silentImporter holds every unit; while until is set its source is paused until then.
type silentImporter struct {
	batch.Importer
	until  time.Time
	asked  int
	during func()
}

func (s *silentImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	s.asked++
	if s.during != nil {
		s.during()
	}
	result := batch.Result{Decisions: make([]library.UnitDecision, len(request.Units)), Placements: make([]*library.Placement, len(request.Units))}
	for i, unit := range request.Units {
		reason := "nothing found"
		if !s.until.IsZero() {
			httpx.Heed(batch.Listening(ctx, unit), &httpx.PausedError{Provider: "catalogue", Until: s.until})
		}
		result.Decisions[i] = library.UnitDecision{UnitID: request.UnitIDs[i], Decision: library.UnitQueue, Reason: reason}
	}
	return result, nil
}

func silentFixture(t *testing.T) (*fixture, *silentImporter, *importjob.RetryJob, library.Unit) {
	t.Helper()
	fx := newFixture(t, "Artist/Album/01.flac")
	importer := &silentImporter{Importer: musicImporters(fx.tool, nil, nil)["music"], until: fx.clock.Now().Add(time.Hour)}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.90), Importers: map[string]batch.Importer{"music": importer},
		Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	category := int64(9)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, CategoryID: &category, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
	units, _ := fx.sessions().ListUnits(t.Context(), done[0].ID)
	want := library.SilentReason("catalogue", importer.until)
	if len(units) != 1 || units[0].Decision != library.UnitQueue || units[0].Reason != want {
		t.Fatalf("units = %+v, want one held saying %q", units, want)
	}
	retry := importjob.NewRetryJob(fx.sessions(), manualCommitter(fx, nil), nil).WithMatching(job)
	return fx, importer, retry, units[0]
}

func TestRetryJob_MatchesAgainOnceASilentSourceIsBack(t *testing.T) {
	fx, importer, retry, unit := silentFixture(t)
	run := func(wantAsked int, wantReason string) {
		t.Helper()
		if err := retry.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got, _ := fx.sessions().GetUnit(t.Context(), unit.ID)
		if importer.asked != wantAsked || got.Decision != library.UnitQueue || got.Reason != wantReason {
			t.Fatalf("asked %d, unit %q %q; want %d asks and %q", importer.asked, got.Decision, got.Reason, wantAsked, wantReason)
		}
	}
	first := unit.Reason
	run(1, first)
	fx.clock.Advance(2 * time.Hour)
	importer.until = fx.clock.Now().Add(time.Hour)
	run(2, library.SilentReason("catalogue", importer.until))
	fx.clock.Advance(2 * time.Hour)
	importer.until = time.Time{}
	run(3, "nothing found")
	run(3, "nothing found")
}

func TestRetryJob_LeavesWhatAPersonDecidedWhileItAsked(t *testing.T) {
	fx, importer, retry, unit := silentFixture(t)
	fx.clock.Advance(2 * time.Hour)
	importer.until = time.Time{}
	importer.during = func() {
		dismissed := library.UnitDecision{UnitID: unit.ID, Decision: library.UnitSkip, Reason: library.UnitReasonDismissed}
		if err := fx.sessions().SetUnitDecisions(t.Context(), unit.SessionID, []library.UnitDecision{dismissed}); err != nil {
			t.Fatal(err)
		}
	}
	if err := retry.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, _ := fx.sessions().GetUnit(t.Context(), unit.ID)
	if importer.asked != 2 || got.Decision != library.UnitSkip || got.Reason != library.UnitReasonDismissed {
		t.Fatalf("asked %d, unit = %+v, want the dismissal kept", importer.asked, got)
	}
}

// correctedImporter holds every unit, saying a correction named it.
type correctedImporter struct{ batch.Importer }

func (correctedImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	result := batch.Result{Decisions: make([]library.UnitDecision, len(request.Units)), Placements: make([]*library.Placement, len(request.Units))}
	for i, unit := range request.Units {
		batch.NoteCorrected(ctx, unit, model.Identification{Strategy: batch.EvidenceLearned, ExternalID: &model.ExternalID{Provider: "catalogue", ExternalID: "7"}})
		result.Decisions[i] = library.UnitDecision{UnitID: request.UnitIDs[i], Decision: library.UnitQueue, Reason: batch.ReasonPreview}
	}
	return result, nil
}

func TestImport_SaysAUnitMatchesAnEarlierCorrection(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac")
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.90), Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock,
		Importers: map[string]batch.Importer{"music": correctedImporter{musicImporters(fx.tool, nil, nil)["music"]}}, Logger: slog.New(slog.DiscardHandler),
	})
	category := int64(9)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, CategoryID: &category, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
	units, _ := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if len(units) != 1 || units[0].Reason != library.UnitReasonLearned || !strings.Contains(units[0].CandidatesJSON, "catalogue") {
		t.Fatalf("units = %+v, want one held saying a correction named it, with that reading", units)
	}
}
