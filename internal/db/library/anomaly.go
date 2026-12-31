package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/findings"
)

// lostListed is how many lost parts a finding names.
const lostListed = 20

// observeChange raises, refreshes or closes the finding of a change to a work with files, and says whether the change
// waits for a person. A work with no file has no root to show it under and nothing of the person's to lose.
func observeChange(ctx context.Context, queries *librarydb.Queries, now int64, check findings.Key, workID int64, label string, failing bool, evidence []findings.Fact) (bool, error) {
	root, err := queries.AnomalyWorkRoot(ctx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("library: root of work %d: %w", workID, err)
	}
	if failing {
		encoded, err := encodeEvidence(evidence)
		if err != nil {
			return false, err
		}
		row, err := queries.GetFindingFor(ctx, librarydb.GetFindingForParams{CheckKey: string(check), SubjectKind: string(findings.SubjectWork), SubjectID: workID})
		switch {
		case err == nil && row.State == string(findings.Fixed) && row.Resolution == findings.Accepted && row.EvidenceJson == encoded:
			return false, nil
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return false, fmt.Errorf("library: finding of work %d: %w", workID, err)
		}
	}
	err = recordOne(ctx, queries, findings.Observation{
		Check: check, Kind: findings.SubjectWork, SubjectID: workID, RootFolderID: root, WorkID: workID, Label: label,
		Failing: failing, Evidence: evidence,
	}, now)
	if err != nil {
		return false, fmt.Errorf("library: record %s of work %d: %w", check, workID, err)
	}
	return failing, nil
}

// holdsRename says a refresh that reads like another work is to wait: nothing of it is written until a person accepts.
func holdsRename(ctx context.Context, queries *librarydb.Queries, now, workID int64, write SeriesWrite) (bool, error) {
	work, err := queries.GetWork(ctx, workID)
	if err != nil {
		return false, fmt.Errorf("library: read work %d: %w", workID, err)
	}
	var oldYear, newYear int64
	if work.Year.Valid {
		oldYear = work.Year.Int64
	}
	if write.Year != nil {
		newYear = *write.Year
	}
	renamed := findings.Renamed(work.CanonicalTitle, oldYear, write.Work.CanonicalTitle, write.Aliases, newYear)
	return observeChange(ctx, queries, now, findings.TitleChanged, workID, work.CanonicalTitle, renamed, []findings.Fact{
		{Key: "old", Value: fmt.Sprintf("%s (%d)", work.CanonicalTitle, oldYear)},
		{Key: "new", Value: fmt.Sprintf("%s (%d)", write.Work.CanonicalTitle, newYear)},
	})
}

// acceptedLoss says a person accepted the loss of parts last found for the work.
func acceptedLoss(ctx context.Context, queries *librarydb.Queries, workID int64) (bool, error) {
	row, err := queries.GetFindingFor(ctx, librarydb.GetFindingForParams{CheckKey: string(findings.PartsLost), SubjectKind: string(findings.SubjectWork), SubjectID: workID})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return row.State == string(findings.Fixed) && row.Resolution == findings.Accepted, err
}

// WorkSubject is one work the anomaly sweep judges.
type WorkSubject struct {
	WorkID, RootFolderID, Year, ListedMs, MeasuredMs int64
	Title                                            string
}

// Works pages through the works the sweep judges, by id.
func (f Findings) Works(ctx context.Context, afterID int64, limit int) ([]WorkSubject, error) {
	rows, err := librarydb.New(f.store.Read()).AnomalyWorks(ctx, librarydb.AnomalyWorksParams{After: afterID, Page: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("library: list works to judge: %w", err)
	}
	out := make([]WorkSubject, len(rows))
	for index, row := range rows {
		out[index] = WorkSubject{
			WorkID: row.ID, RootFolderID: row.RootFolderID, Year: row.Year, ListedMs: row.RuntimeMs, MeasuredMs: row.DurationMs,
			Title: row.CanonicalTitle,
		}
	}
	return out, nil
}
