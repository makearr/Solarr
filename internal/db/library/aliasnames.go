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

// otherNames are the aliases worth keeping beside name: trimmed, each once, never the name itself.
func otherNames(name string, aliases []string) []string {
	var out []string
	for _, alias := range aliases {
		alias = strings.TrimSpace(alias)
		if alias != "" && AliasKey(alias) != "" && !strings.EqualFold(alias, name) && !slices.Contains(out, alias) {
			out = append(out, alias)
		}
	}
	return out
}

func addOrganisationAliases(ctx context.Context, queries *librarydb.Queries, organisationID int64, name, source string, aliases []string) error {
	for _, alias := range otherNames(name, aliases) {
		if err := queries.AddOrganisationAlias(ctx, librarydb.AddOrganisationAliasParams{
			OrganisationID: organisationID, Alias: alias, AliasKey: AliasKey(alias), Source: source,
		}); err != nil {
			return fmt.Errorf("library: alias of organisation %d: %w", organisationID, err)
		}
	}
	return nil
}

// organisationByAlias is the one organisation of the kind known by the name; a name several share decides nothing.
func organisationByAlias(ctx context.Context, queries *librarydb.Queries, kind, name string) (int64, bool, error) {
	ids, err := queries.FindOrganisationsByAlias(ctx, librarydb.FindOrganisationsByAliasParams{Kind: kind, AliasKey: AliasKey(name)})
	if err != nil {
		return 0, false, err
	}
	if len(ids) == 0 {
		ids, err = organisationsByListedName(ctx, queries, kind, name)
	}
	if err != nil || len(ids) != 1 {
		return 0, false, err
	}
	return ids[0], true, nil
}

// listedSameNames are what the alias lists call the same organisation. An imprint or sublabel is not the same one: it
// stands under its parent and is never linked to it.
func listedSameNames(ctx context.Context, queries *librarydb.Queries, kind, name string) ([]string, error) {
	key := AliasKey(name)
	rows, err := queries.ListListedOrganisationNames(ctx, librarydb.ListListedOrganisationNamesParams{Entity: kind, Key: key})
	if err != nil {
		return nil, err
	}
	var names []string
	for _, row := range rows {
		if row.Kind == ListedImprint || row.Kind == ListedSublabel {
			continue
		}
		other := row.Name
		if AliasKey(row.Alias) != key {
			other = row.Alias
		}
		if AliasKey(other) != key && !slices.ContainsFunc(names, func(have string) bool { return AliasKey(have) == AliasKey(other) }) {
			names = append(names, other)
		}
	}
	return names, nil
}

func organisationsByListedName(ctx context.Context, queries *librarydb.Queries, kind, name string) ([]int64, error) {
	names, err := listedSameNames(ctx, queries, kind, name)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, other := range names {
		found, err := queries.FindOrganisationByName(ctx, librarydb.FindOrganisationByNameParams{Kind: kind, Name: other})
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, err
		case !slices.Contains(ids, found.ID):
			ids = append(ids, found.ID)
		}
	}
	return ids, nil
}

// StudioAlsoKnownAs is the one studio known by the name beside its own, "" when none or several are.
func (r SeriesReader) StudioAlsoKnownAs(ctx context.Context, name string) (string, error) {
	queries := librarydb.New(r.store.Read())
	names, err := queries.FindOrganisationNamesByAlias(ctx, librarydb.FindOrganisationNamesByAliasParams{Kind: "studio", AliasKey: AliasKey(name)})
	if err == nil && len(names) == 0 {
		names, err = listedSameNames(ctx, queries, "studio", name)
	}
	if err != nil {
		return "", fmt.Errorf("library: studio also known as: %w", err)
	}
	if len(names) != 1 {
		return "", nil
	}
	return names[0], nil
}

// SceneOtherNames are the other names of a work's studio and of the people credited on it in the role.
func (r SeriesReader) SceneOtherNames(ctx context.Context, workID int64, studio, role string) (studios, people []string, err error) {
	queries := librarydb.New(r.store.Read())
	if studios, err = queries.ListAliasesOfOrganisation(ctx, librarydb.ListAliasesOfOrganisationParams{Name: studio, Kind: "studio"}); err != nil {
		return nil, nil, fmt.Errorf("library: other names of the studio of work %d: %w", workID, err)
	}
	if people, err = queries.ListAliasesOfWorkCredits(ctx, librarydb.ListAliasesOfWorkCreditsParams{WorkID: workID, Role: role}); err != nil {
		return nil, nil, fmt.Errorf("library: other names of the people of work %d: %w", workID, err)
	}
	return studios, people, nil
}

// SetAliases replaces what source says a collection is also called.
func (f Franchises) SetAliases(ctx context.Context, id int64, name, source string, aliases []FranchiseAlias) error {
	err := f.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteCollectionAliases(ctx, librarydb.DeleteCollectionAliasesParams{CollectionID: id, Source: source}); err != nil {
			return err
		}
		for _, alias := range aliases {
			for _, other := range otherNames(name, []string{alias.Name}) {
				if err := queries.AddCollectionAlias(ctx, librarydb.AddCollectionAliasParams{CollectionID: id, Alias: other, Language: alias.Language, Source: source}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: aliases of collection %d: %w", id, err)
	}
	return nil
}

// FranchiseAlias is another name of a collection.
type FranchiseAlias struct{ Name, Language string }

// AuthorAliases are the other names of a work's credited people in one role: what their provider and the alias lists
// call them. names are the credited names, which a list may know them by.
func (r SeriesReader) AuthorAliases(ctx context.Context, workID, categoryID int64, mediaType, role string, names []string) ([]string, error) {
	queries := librarydb.New(r.store.Read())
	found, err := queries.ListAliasesOfWorkCredits(ctx, librarydb.ListAliasesOfWorkCreditsParams{WorkID: workID, Role: role})
	if err != nil {
		return nil, fmt.Errorf("library: other names of the people of work %d: %w", workID, err)
	}
	byID, err := queries.ListListedAliasesOfWorkCredits(ctx, librarydb.ListListedAliasesOfWorkCreditsParams{WorkID: workID, Role: role, CategoryID: categoryID})
	if err != nil {
		return nil, fmt.Errorf("library: listed names of the people of work %d: %w", workID, err)
	}
	found = append(found, byID...)
	for _, name := range names {
		byName, err := queries.ListListedAliasesOfPersonName(ctx, librarydb.ListListedAliasesOfPersonNameParams{MediaType: mediaType, NameKey: AliasKey(name), CategoryID: categoryID})
		if err != nil {
			return nil, fmt.Errorf("library: listed names of %q: %w", name, err)
		}
		found = append(found, byName...)
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// OtherTitles are the titles of the other works of a work's credited people in one role, and those the sources listed
// for its author and series.
func (r SeriesReader) OtherTitles(ctx context.Context, workID int64, mediaType, role string) ([]string, error) {
	queries := librarydb.New(r.store.Read())
	titles, err := queries.ListOtherTitlesOfWorkCredits(ctx, librarydb.ListOtherTitlesOfWorkCreditsParams{WorkID: workID, Role: role, MediaType: mediaType})
	if err != nil {
		return nil, fmt.Errorf("library: other titles of the people of work %d: %w", workID, err)
	}
	fields, err := queries.ListWorkFields(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: fields of work %d: %w", workID, err)
	}
	for _, field := range fields {
		if field.Field == WorkFieldOtherTitles && field.Value.String != "" {
			titles = append(titles, strings.Split(field.Value.String, "\n")...)
		}
	}
	slices.Sort(titles)
	return slices.Compact(titles), nil
}
