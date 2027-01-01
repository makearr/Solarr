package library

import (
	"context"
	"fmt"
	"slices"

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

// Imprints are the names the lists give as imprints of a publisher, under any of the names it goes by.
func (r SeriesReader) Imprints(ctx context.Context, name string) ([]string, error) {
	same, _, err := r.PublisherKin(ctx, name)
	if err != nil {
		return nil, err
	}
	queries := librarydb.New(r.store.Read())
	var out []string
	seen := map[string]bool{}
	// The lists name a house in full ("Acme Comics") where a source may print it short.
	for _, house := range append([]string{name, name + " Comics"}, same...) {
		key := AliasKey(house)
		rows, err := queries.ListListedOrganisationNames(ctx, librarydb.ListListedOrganisationNamesParams{Entity: "publisher", Key: key})
		if err != nil {
			return nil, fmt.Errorf("library: imprints of %q: %w", house, err)
		}
		for _, row := range rows {
			if row.Kind == ListedImprint && AliasKey(row.Name) == key && !seen[AliasKey(row.Alias)] {
				seen[AliasKey(row.Alias)] = true
				out = append(out, row.Alias)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}
