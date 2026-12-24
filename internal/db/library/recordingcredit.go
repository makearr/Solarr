package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// RecordingCredit is one person's part in a recording; an empty Recording means the whole release.
type RecordingCredit struct {
	Recording, Role, Name, ArtistID string
	SortName                        string
}

// CreditsToAsk is a work and the release whose credits it lacks, with its genres.
type CreditsToAsk struct {
	WorkID    int64
	ReleaseID string
	Genres    string
}

// RecordingWork is the composition a recording performs and its movement; Total is 0 where unknown.
type RecordingWork struct {
	Recording, WorkID, Work, Movement string
	Number, Total                     int
}

// RecordingCredits keeps who made each work's recordings.
type RecordingCredits struct{ store *store.Store }

// NewRecordingCredits builds it over an open library store.
func NewRecordingCredits(opened *store.Store) RecordingCredits {
	return RecordingCredits{store: opened}
}

// ToAsk answers the works with files under the roots whose release was never asked, after afterID, by id.
func (r RecordingCredits) ToAsk(ctx context.Context, editionProvider string, rootFolderIDs []int64, afterID int64, limit int) ([]CreditsToAsk, error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(r.store.Read()).ListWorksToAskCredits(ctx, librarydb.ListWorksToAskCreditsParams{
		EditionProvider: editionProvider, AfterID: afterID, RootFolderIds: string(roots), PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list works to ask credits: %w", err)
	}
	works := make([]CreditsToAsk, len(rows))
	for i, row := range rows {
		works[i] = CreditsToAsk{WorkID: row.WorkID, ReleaseID: row.ReleaseID, Genres: row.Genres}
	}
	return works, nil
}

// Answer makes the credits and compositions the work's whole set and notes the release asked.
func (r RecordingCredits) Answer(ctx context.Context, asked CreditsToAsk, credits []RecordingCredit, works []RecordingWork) error {
	err := r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteRecordingCredits(ctx, asked.WorkID); err != nil {
			return err
		}
		for position, credit := range credits {
			if err := queries.CreateRecordingCredit(ctx, librarydb.CreateRecordingCreditParams{
				WorkID: asked.WorkID, Recording: credit.Recording, Role: credit.Role, Name: credit.Name,
				ArtistID: credit.ArtistID, Position: int64(position), SortName: credit.SortName,
			}); err != nil {
				return err
			}
		}
		if err := queries.DeleteRecordingWorks(ctx, asked.WorkID); err != nil {
			return err
		}
		for _, composed := range works {
			if err := queries.CreateRecordingWork(ctx, librarydb.CreateRecordingWorkParams{
				WorkID: asked.WorkID, Recording: composed.Recording, MbWorkID: composed.WorkID, Composition: composed.Work,
				Movement: composed.Movement, MovementNumber: int64(composed.Number), MovementTotal: int64(composed.Total),
			}); err != nil {
				return err
			}
		}
		return queries.SetRecordingCreditAsked(ctx, librarydb.SetRecordingCreditAskedParams{
			WorkID: asked.WorkID, ReleaseID: asked.ReleaseID, AskedAt: r.store.Now().Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("library: keep credits of work %d: %w", asked.WorkID, err)
	}
	return nil
}

// Of answers one recording's credits with the whole release's, each person once per role.
func (r RecordingCredits) Of(ctx context.Context, workID int64, recording string) ([]RecordingCredit, error) {
	rows, err := librarydb.New(r.store.Read()).ListRecordingCredits(ctx, librarydb.ListRecordingCreditsParams{WorkID: workID, Recording: recording})
	if err != nil {
		return nil, fmt.Errorf("library: list recording credits: %w", err)
	}
	credits := make([]RecordingCredit, 0, len(rows))
	for _, row := range rows {
		credit := RecordingCredit{Recording: recording, Role: row.Role, Name: row.Name, ArtistID: row.ArtistID, SortName: row.SortName}
		if !slices.Contains(credits, credit) {
			credits = append(credits, credit)
		}
	}
	return credits, nil
}

// Works answers the composition each of a work's recordings performs, by recording.
func (r RecordingCredits) Works(ctx context.Context, workID int64) (map[string]RecordingWork, error) {
	return recordingWorks(ctx, librarydb.New(r.store.Read()), workID)
}

func recordingWorks(ctx context.Context, queries *librarydb.Queries, workID int64) (map[string]RecordingWork, error) {
	rows, err := queries.ListRecordingWorks(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list recording works: %w", err)
	}
	works := make(map[string]RecordingWork, len(rows))
	for _, row := range rows {
		works[row.Recording] = RecordingWork{
			Recording: row.Recording, WorkID: row.MbWorkID, Work: row.Composition, Movement: row.Movement,
			Number: int(row.MovementNumber), Total: int(row.MovementTotal),
		}
	}
	return works, nil
}

// Genres answers a work's genres of every source.
func (r RecordingCredits) Genres(ctx context.Context, workID int64) (string, error) {
	genres, err := librarydb.New(r.store.Read()).GetWorkGenreNames(ctx, workID)
	if err != nil {
		return "", fmt.Errorf("library: genres of work %d: %w", workID, err)
	}
	return genres, nil
}
