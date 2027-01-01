package library

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PublisherKin are the other names a publisher goes by, and the houses the name is an imprint of with theirs.
func (r SeriesReader) PublisherKin(ctx context.Context, name string) (same, parents []string, err error) {
	queries := librarydb.New(r.store.Read())
	read := func(name string) ([]string, error) {
		own, err := queries.FindOrganisationNamesByAlias(ctx, librarydb.FindOrganisationNamesByAliasParams{Kind: "publisher", AliasKey: AliasKey(name)})
		if err != nil {
			return nil, err
		}
		listed, err := listedSameNames(ctx, queries, "publisher", name)
		return append(own, listed...), err
	}
	if same, err = read(name); err != nil {
		return nil, nil, fmt.Errorf("library: publisher %q: %w", name, err)
	}
	key := AliasKey(name)
	rows, err := queries.ListListedOrganisationNames(ctx, librarydb.ListListedOrganisationNamesParams{Entity: "publisher", Key: key})
	if err != nil {
		return nil, nil, fmt.Errorf("library: imprint %q: %w", name, err)
	}
	for _, row := range rows {
		if row.Kind != ListedImprint || AliasKey(row.Alias) != key {
			continue
		}
		others, err := read(row.Name)
		if err != nil {
			return nil, nil, fmt.Errorf("library: publisher %q: %w", row.Name, err)
		}
		parents = append(append(parents, row.Name), others...)
	}
	return same, parents, nil
}
