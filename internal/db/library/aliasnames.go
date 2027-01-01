package library

import (
	"context"
	"database/sql"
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
	if err != nil || len(ids) != 1 {
		return 0, false, err
	}
	return ids[0], true, nil
}

// StudioAlsoKnownAs is the one studio known by the name beside its own, "" when none or several are.
func (r SeriesReader) StudioAlsoKnownAs(ctx context.Context, name string) (string, error) {
	names, err := librarydb.New(r.store.Read()).FindOrganisationNamesByAlias(ctx, librarydb.FindOrganisationNamesByAliasParams{Kind: "studio", AliasKey: AliasKey(name)})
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
