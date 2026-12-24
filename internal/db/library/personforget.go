package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ErrNoSuchPersonID is returned for an id the person does not hold, or has not forgotten.
var ErrNoSuchPersonID = errors.New("library: the person has no such id")

// PersonID is one provider's id of a person.
type PersonID struct {
	Provider, ExternalID string
}

// ForgottenPersonID is an id a person refused; HolderID is who has it now, 0 when nobody does.
type ForgottenPersonID struct {
	PersonID
	HolderID   int64
	HolderName string
}

// PersonIDs are a person's provider ids, the forgotten ones, and what stands on the person.
type PersonIDs struct {
	Held                     []PersonID
	Forgotten                []ForgottenPersonID
	Works, Follows, Pictures int64
}

// internalPersonID is true for the keys Solarr makes itself, which name nothing at a provider.
func internalPersonID(provider string) bool {
	return provider == providerWikidataNone || strings.HasPrefix(provider, "local:")
}

// IDs lists what ForgetID and RestoreID work on.
func (p People) IDs(ctx context.Context, personID int64) (PersonIDs, error) {
	var ids PersonIDs
	queries := librarydb.New(p.store.Read())
	if _, err := queries.GetPerson(ctx, personID); errors.Is(err, sql.ErrNoRows) {
		return ids, ErrPersonNotFound
	} else if err != nil {
		return ids, fmt.Errorf("library: person %d: %w", personID, err)
	}
	held, err := queries.ListPersonExternalIDs(ctx, personID)
	if err != nil {
		return ids, fmt.Errorf("library: person %d ids: %w", personID, err)
	}
	for _, id := range held {
		ids.Held = append(ids.Held, PersonID{Provider: id.Provider, ExternalID: id.ExternalID})
	}
	ids.Held = slices.DeleteFunc(ids.Held, func(id PersonID) bool { return internalPersonID(id.Provider) })
	forgotten, err := queries.ListForgottenPersonIDs(ctx, personID)
	if err != nil {
		return ids, fmt.Errorf("library: person %d forgotten ids: %w", personID, err)
	}
	for _, row := range forgotten {
		ids.Forgotten = append(ids.Forgotten, ForgottenPersonID{
			PersonID: PersonID{Provider: row.Provider, ExternalID: row.ExternalID}, HolderID: row.HolderID.Int64, HolderName: row.HolderName.String,
		})
	}
	on, err := queries.PersonDependents(ctx, personID)
	if err != nil {
		return ids, fmt.Errorf("library: what stands on person %d: %w", personID, err)
	}
	ids.Works, ids.Follows, ids.Pictures = on.Works, on.Follows, on.Pictures
	return ids, nil
}

// ForgetID takes a wrong id from a person and keeps it from coming back by itself.
func (p People) ForgetID(ctx context.Context, personID int64, id PersonID) error {
	return p.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if internalPersonID(id.Provider) {
			return ErrNoSuchPersonID
		}
		gone, err := queries.DeletePersonExternalID(ctx, librarydb.DeletePersonExternalIDParams{PersonID: personID, Provider: id.Provider, ExternalID: id.ExternalID})
		if err != nil {
			return fmt.Errorf("library: forget %s id of person %d: %w", id.Provider, personID, err)
		}
		if gone == 0 {
			return ErrNoSuchPersonID
		}
		return queries.RefusePersonExternalID(ctx, librarydb.RefusePersonExternalIDParams{
			PersonID: personID, Provider: id.Provider, ExternalID: id.ExternalID, ForgottenAt: p.store.Now().Unix(),
		})
	})
}

// RestoreID takes a forgetting back and gives the id to the person again, unless someone else holds it by now.
func (p People) RestoreID(ctx context.Context, personID int64, id PersonID) error {
	return p.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		allowed, err := queries.AllowPersonExternalID(ctx, librarydb.AllowPersonExternalIDParams{PersonID: personID, Provider: id.Provider, ExternalID: id.ExternalID})
		if err != nil {
			return fmt.Errorf("library: take back %s id of person %d: %w", id.Provider, personID, err)
		}
		if allowed == 0 {
			return ErrNoSuchPersonID
		}
		return queries.AddPersonExternalID(ctx, librarydb.AddPersonExternalIDParams{Provider: id.Provider, ExternalID: id.ExternalID, PersonID: personID})
	})
}
