package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// lostListed is how many lost parts a finding names.
const lostListed = 20

// observeChange raises, refreshes or closes the finding of a change to a work with files, and says whether the change
// waits for a person. A work with no file has no root to show a new one under and nothing of the person's to lose.
func observeChange(ctx context.Context, queries *librarydb.Queries, now int64, check findings.Key, workID int64, label string, failing bool, evidence []findings.Fact) (bool, error) {
	root, err := queries.AnomalyWorkRoot(ctx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		// A change that went away still closes what was raised while the work had files.
		if failing {
			return false, nil
		}
		err = nil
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
	record := recordOne
	if failing {
		record = recordHeld
	}
	err = record(ctx, queries, findings.Observation{
		Check: check, Kind: findings.SubjectWork, SubjectID: workID, RootFolderID: root, WorkID: workID, Label: label,
		Failing: failing, Evidence: evidence,
	}, now)
	if err != nil {
		return false, fmt.Errorf("library: record %s of work %d: %w", check, workID, err)
	}
	return failing, nil
}

// recordHeld records a change that is being held back, which always shows as an open finding with what is held now: no
// quiet time after an answer applies, only a "keep the old" for this very change stays closed.
func recordHeld(ctx context.Context, queries *librarydb.Queries, seen findings.Observation, now int64) error {
	row, err := queries.GetFindingFor(ctx, librarydb.GetFindingForParams{CheckKey: string(seen.Check), SubjectKind: string(seen.Kind), SubjectID: seen.SubjectID})
	if errors.Is(err, sql.ErrNoRows) {
		return recordOne(ctx, queries, seen, now)
	}
	if err != nil {
		return err
	}
	evidence, err := encodeEvidence(seen.Evidence)
	if err != nil {
		return err
	}
	if row.State == string(findings.Open) || row.State == string(findings.Dismissed) && row.EvidenceJson == evidence {
		return recordOne(ctx, queries, seen, now)
	}
	return queries.UpdateFindingSeen(ctx, librarydb.UpdateFindingSeenParams{
		ID: row.ID, RootFolderID: seen.RootFolderID, SubjectLabel: seen.Label, WorkID: seen.WorkID, Now: now,
		State: string(findings.Open), EvidenceJson: evidence,
	})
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
	// Parted is a work made of episodes or issues, whose own length is none of a file's; BadDate is one of their dates
	// that cannot be.
	Parted  bool
	BadDate string
}

// Works pages through the works the sweep judges, by id.
func (f Findings) Works(ctx context.Context, afterID int64, currentYear, limit int) ([]WorkSubject, error) {
	rows, err := librarydb.New(f.store.Read()).AnomalyWorks(ctx, librarydb.AnomalyWorksParams{
		After: afterID, Page: int64(limit), Earliest: sql.NullString{String: strconv.Itoa(findings.EarliestYear), Valid: true},
		Latest: sql.NullString{String: strconv.Itoa(currentYear + findings.Announced + 1), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("library: list works to judge: %w", err)
	}
	out := make([]WorkSubject, len(rows))
	for index, row := range rows {
		out[index] = WorkSubject{
			WorkID: row.ID, RootFolderID: row.RootFolderID, Year: row.Year, ListedMs: row.RuntimeMs, MeasuredMs: row.DurationMs,
			Title: row.CanonicalTitle, Parted: row.Parted != 0, BadDate: row.BadDate,
		}
	}
	return out, nil
}

// Placing is one file a scan is about to put on a work: the library's own by WorkID, or a source's by its id.
type Placing struct {
	MediaObjectID, WorkID int64
	Provider, ExternalID  string
	Title, RelPath        string
}

// HoldSwitched finds the files a scan would move to another title than the one they are on, and keeps them where they
// are: the answer is those, each listed for a person with both titles.
func (p Physical) HoldSwitched(ctx context.Context, now, rootFolderID int64, placings []Placing) (map[int64]bool, error) {
	held := map[int64]bool{}
	var observations []findings.Observation
	queries := librarydb.New(p.store.Read())
	for _, placing := range placings {
		on, err := queries.AnomalyFileWorks(ctx, librarydb.AnomalyFileWorksParams{
			MediaObjectID: placing.MediaObjectID, Provider: placing.Provider, ExternalID: placing.ExternalID,
		})
		if err != nil {
			return nil, fmt.Errorf("library: works of file %d: %w", placing.MediaObjectID, err)
		}
		if len(on) == 0 {
			continue
		}
		// The same title under another source's id is the same work.
		title := titlekey.Fold(placing.Title, titlekey.WordsNoArticle)
		switched := title != "" || placing.WorkID > 0
		for _, work := range on {
			if work.ID == placing.WorkID || work.Named || title != "" && titlekey.Fold(work.CanonicalTitle, titlekey.WordsNoArticle) == title {
				switched = false
			}
		}
		if switched {
			held[placing.MediaObjectID] = true
		}
		var evidence []findings.Fact
		if switched {
			if evidence, err = switchEvidence(ctx, queries, on[0].ID, on[0].CanonicalTitle, placing); err != nil {
				return nil, err
			}
		}
		observations = append(observations, findings.Observation{
			Check: findings.WorkSwitched, Kind: findings.SubjectFile, SubjectID: placing.MediaObjectID, RootFolderID: rootFolderID,
			WorkID: on[0].ID, Label: placing.RelPath, Failing: switched,
			Evidence: evidence,
		})
	}
	if len(observations) == 0 {
		return held, nil
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, one := range observations {
			record := recordOne
			if one.Failing {
				record = recordHeld
			}
			if err := record(ctx, queries, one, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("library: record switched files: %w", err)
	}
	return held, nil
}

// switchEvidence names both titles for a person, and both sources' ids for accepting the change and taking it back.
func switchEvidence(ctx context.Context, queries *librarydb.Queries, oldID int64, oldTitle string, placing Placing) ([]findings.Fact, error) {
	ids := func(key string, workID int64) ([]findings.Fact, error) {
		rows, err := queries.ListWorkExternalIDs(ctx, workID)
		if err != nil {
			return nil, fmt.Errorf("library: ids of work %d: %w", workID, err)
		}
		facts := make([]findings.Fact, len(rows))
		for index, row := range rows {
			facts[index] = findings.IDFact(key, row.Provider, row.ExternalID)
		}
		return facts, nil
	}
	title := placing.Title
	if title == "" && placing.WorkID > 0 {
		var err error
		if title, err = queries.LearnedWorkTitle(ctx, placing.WorkID); err != nil {
			return nil, fmt.Errorf("library: title of work %d: %w", placing.WorkID, err)
		}
	}
	evidence := []findings.Fact{{Key: "old", Value: oldTitle}, {Key: "new", Value: title}}
	switch {
	case placing.ExternalID != "":
		evidence = append(evidence, findings.IDFact(findings.FactNewID, placing.Provider, placing.ExternalID))
	case placing.WorkID > 0:
		added, err := ids(findings.FactNewID, placing.WorkID)
		if err != nil {
			return nil, err
		}
		evidence = append(evidence, added...)
	}
	before, err := ids(findings.FactOldID, oldID)
	return append(evidence, before...), err
}
