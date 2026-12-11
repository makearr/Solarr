package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ErrLogoNotNamed is a pick of an address no provider named for the organisation.
var ErrLogoNotNamed = errors.New("library: that logo is not one a provider named")

// Logos is the logo in use and every logo a provider named for the organisation, the one in use first.
func (o Organisations) Logos(ctx context.Context, organisationID int64) (current string, all []string, err error) {
	row, err := librarydb.New(o.store.Read()).GetOrganisationLogos(ctx, organisationID)
	if err != nil {
		return "", nil, fmt.Errorf("library: organisation %d logos: %w", organisationID, err)
	}
	var named []string
	// A malformed list is an organisation with none named: the logo in use still stands.
	_ = json.Unmarshal([]byte(row.Logos), &named)
	if row.Logo != "" {
		all = append(all, row.Logo)
	}
	for _, address := range named {
		if address != "" && !slices.Contains(all, address) {
			all = append(all, address)
		}
	}
	return row.Logo, all, nil
}

// ChooseLogo makes one of the logos providers named the organisation's own; later provider refreshes keep it.
func (o Organisations) ChooseLogo(ctx context.Context, organisationID int64, address string) error {
	_, all, err := o.Logos(ctx, organisationID)
	if err != nil {
		return err
	}
	if !slices.Contains(all, address) {
		return ErrLogoNotNamed
	}
	err = o.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).ChooseOrganisationLogo(ctx, librarydb.ChooseOrganisationLogoParams{Logo: address, ID: organisationID})
	})
	if err != nil {
		return fmt.Errorf("library: choose logo of organisation %d: %w", organisationID, err)
	}
	return nil
}
