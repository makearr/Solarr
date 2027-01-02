package library

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/samework"
)

// seriesCreditChunk keeps each credit transaction under the bulk-write budget (ADR-3).
const seriesCreditChunk = 80

// writeCredits resolves each credited person by provider id, creating who is new, and stores the credit on the work
// or on the episode its PartRef names. A refresh adds and updates; a credit a provider dropped is left in place.
// A folded record spells some people differently: one already credited in the role is not credited again.
func (s Series) writeCredits(ctx context.Context, at time.Time, workID int64, partIDs map[string]int64, credits []SeriesCreditWrite, folded bool) error {
	for start := 0; start < len(credits); start += seriesCreditChunk {
		chunk := credits[start:min(start+seriesCreditChunk, len(credits))]
		err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			var credited []int64
			var held []librarydb.ListWorkCreditsNamedRow
			if folded {
				var err error
				if held, err = queries.ListWorkCreditsNamed(ctx, workID); err != nil {
					return fmt.Errorf("credits held: %w", err)
				}
			}
			for _, credit := range chunk {
				if credit.PartRef == "" && slices.ContainsFunc(held, func(other librarydb.ListWorkCreditsNamedRow) bool {
					return other.Role == credit.Role && samework.SamePerson(other.Name, credit.Name)
				}) {
					continue
				}
				partID := int64(0)
				if credit.PartRef != "" {
					id, found := partIDs[credit.PartRef]
					if !found {
						continue
					}
					partID = id
				}
				personID, err := findOrCreatePerson(ctx, tx, queries, at, PersonLink{
					Provider: credit.Provider, ExternalID: credit.ExternalID,
					Person: PersonIdentity{Name: credit.Name, Kind: "Person", ImageURL: credit.ImageURL},
				})
				if err != nil {
					return fmt.Errorf("person %s:%s: %w", credit.Provider, credit.ExternalID, err)
				}
				for _, id := range credit.ExternalIDs {
					if err := queries.AddPersonExternalID(ctx, librarydb.AddPersonExternalIDParams{
						Provider: id.Provider, ExternalID: id.ExternalID, PersonID: personID,
					}); err != nil {
						return fmt.Errorf("person %s:%s: %w", id.Provider, id.ExternalID, err)
					}
				}
				if credit.ImageURL != "" {
					if err := queries.SetPersonImageURL(ctx, librarydb.SetPersonImageURLParams{ImageUrl: credit.ImageURL, ID: personID}); err != nil {
						return fmt.Errorf("person image: %w", err)
					}
				}
				if credit.SortName != "" && credit.SortName != credit.Name {
					if err := queries.FileUnfiledPerson(ctx, librarydb.FileUnfiledPersonParams{SortName: credit.SortName, ID: personID}); err != nil {
						return fmt.Errorf("person sort name: %w", err)
					}
				}
				if err := queries.AddCredit(ctx, librarydb.AddCreditParams{
					PersonID: personID, WorkID: workID, EditionID: 0, PartID: partID, Role: credit.Role,
					Character: credit.Character, Ord: sql.NullInt64{Int64: int64(credit.Ord), Valid: true},
				}); err != nil {
					return fmt.Errorf("credit: %w", err)
				}
				credited = append(credited, personID)
			}
			return refreshPeople(ctx, queries, credited)
		})
		if err != nil {
			return fmt.Errorf("library: write series credits: %w", err)
		}
	}
	return nil
}

// MarkRefreshAttempt records that a refresh was tried at the given time without changing anything else.
func (s Series) MarkRefreshAttempt(ctx context.Context, at time.Time, workID int64) error {
	return s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpdateWorkTimestamp(ctx, librarydb.UpdateWorkTimestampParams{UpdatedAt: at.Unix(), ID: workID})
	})
}
