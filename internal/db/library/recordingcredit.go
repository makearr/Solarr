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
}

// CreditsToAsk is a work and the release whose credits it lacks.
type CreditsToAsk struct {
	WorkID    int64
	ReleaseID string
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
		works[i] = CreditsToAsk{WorkID: row.WorkID, ReleaseID: row.ReleaseID}
	}
	return works, nil
}

// Answer makes the credits the work's whole set and notes the release asked.
func (r RecordingCredits) Answer(ctx context.Context, asked CreditsToAsk, credits []RecordingCredit) error {
	err := r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteRecordingCredits(ctx, asked.WorkID); err != nil {
			return err
		}
		for position, credit := range credits {
			if err := queries.CreateRecordingCredit(ctx, librarydb.CreateRecordingCreditParams{
				WorkID: asked.WorkID, Recording: credit.Recording, Role: credit.Role, Name: credit.Name,
				ArtistID: credit.ArtistID, Position: int64(position),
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
		credit := RecordingCredit{Recording: recording, Role: row.Role, Name: row.Name, ArtistID: row.ArtistID}
		if !slices.Contains(credits, credit) {
			credits = append(credits, credit)
		}
	}
	return credits, nil
}
