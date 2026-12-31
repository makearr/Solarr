package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// aliasSourceStyle marks the spelling a name style shows.
const aliasSourceStyle = "style"

// styleBatch bounds one write of the name style passes.
const styleBatch = 200

// PersonToName is an artist not asked for a style yet, with their id at the source.
type PersonToName struct {
	ID             int64
	Name, ArtistID string
}

// PeopleToName answers the artists never asked for style, after afterID, by id.
func (n NamesStore) PeopleToName(ctx context.Context, of NamesAskedOf, style string, categoryIDs []int64, afterID int64, limit int) ([]PersonToName, error) {
	categories, err := json.Marshal(categoryIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(n.store.Read()).ListPeopleToName(ctx, librarydb.ListPeopleToNameParams{
		ArtistProvider: of.ArtistProvider, AfterID: afterID, Style: style, ArtistRole: of.ArtistRole,
		CategoryIds: string(categories), PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list artists to ask names: %w", err)
	}
	people := make([]PersonToName, len(rows))
	for i, row := range rows {
		people[i] = PersonToName{ID: row.ID, Name: row.Name, ArtistID: row.ArtistID}
	}
	return people, nil
}

// AnswerPerson keeps the name a person has in style, empty for none.
func (n NamesStore) AnswerPerson(ctx context.Context, personID int64, style, name string) error {
	err := n.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetPersonNameStyle(ctx, librarydb.SetPersonNameStyleParams{PersonID: personID, Style: style, Name: name})
	})
	if err != nil {
		return fmt.Errorf("library: record the %s name of person %d: %w", style, personID, err)
	}
	return nil
}

// Show lists and sorts every asked person under their name in style, without changing the name everything else works
// with; the shown one becomes an alias, so a search by either finds them. A name typed by hand stays.
func (n NamesStore) Show(ctx context.Context, style string) error {
	after := int64(0)
	for {
		rows, err := librarydb.New(n.store.Read()).ListPeopleToShow(ctx, librarydb.ListPeopleToShowParams{Style: style, AfterID: after, PageSize: styleBatch})
		if err != nil || len(rows) == 0 {
			return err
		}
		err = n.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, row := range rows {
				after = row.ID
				if row.Styled != "" {
					if err := queries.AddPersonAlias(ctx, librarydb.AddPersonAliasParams{PersonID: row.ID, Alias: row.Styled, Normalized: normalizedAlias(row.Styled), Source: aliasSourceStyle}); err != nil {
						return err
					}
				}
				if err := queries.ShowPersonAs(ctx, librarydb.ShowPersonAsParams{Shown: row.Styled, ID: row.ID}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: show %s names: %w", style, err)
		}
	}
}

// ShowOriginal lists everyone under their own name again.
func (n NamesStore) ShowOriginal(ctx context.Context) error {
	for {
		var changed int64
		err := n.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			var err error
			changed, err = librarydb.New(tx).ShowOriginalNames(ctx, styleBatch)
			return err
		})
		if err != nil {
			return fmt.Errorf("library: show original names: %w", err)
		}
		if changed == 0 {
			return nil
		}
	}
}
