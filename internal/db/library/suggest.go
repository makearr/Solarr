package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// GenreTree answers the genre tree's genres the names mean, by name or alias, and every genre above them, lower-cased;
// a name the genre tree does not know is left out. It only reads.
func (p People) GenreTree(ctx context.Context, genreTree string, names []string) (map[string]bool, error) {
	queries := librarydb.New(p.store.Read())
	tree := map[string]bool{}
	for _, name := range names {
		// A genre no tree lists still matches a rule that names it (a kind's "Amateur" or "Light Novel").
		tree[strings.ToLower(strings.TrimSpace(name))] = true
		ids, err := queries.ListTagsByAlias(ctx, librarydb.ListTagsByAliasParams{Alias: slugify(name), GenreTree: genreTree})
		if err != nil {
			return nil, fmt.Errorf("library: genre %q: %w", name, err)
		}
		if tag, err := queries.GetTagBySlug(ctx, genreTreeSlug(genreTree, name)); err == nil {
			ids = append(ids, tag.ID)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("library: genre %q: %w", name, err)
		}
		for _, id := range ids {
			above, err := queries.ListTagAncestorNames(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("library: genres above %q: %w", name, err)
			}
			for _, genre := range above {
				tree[strings.ToLower(genre)] = true
			}
		}
	}
	return tree, nil
}

// WorkTraits are the facts a library's rules read of a work it holds.
type WorkTraits struct {
	WorkID           int64
	Title, MediaType string
	Language         string
	Country          string
	AniList          bool
	RatingAge        int64
	// Genres are its genres and every genre above them, lower-cased.
	Genres map[string]bool
	// LeadName is who the work is by, empty when none; Matched says a metadata source knows it.
	LeadName string
	Matched  bool
}

// CategoriesOfWork are the libraries a work is held or wanted in.
func (w Works) CategoriesOfWork(ctx context.Context, workID int64) ([]int64, error) {
	ids, err := librarydb.New(w.store.Read()).ListCategoriesOfWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: libraries of work %d: %w", workID, err)
	}
	return ids, nil
}

// TraitsInCategory answers the facts of every work a library holds, by title.
func (w Works) TraitsInCategory(ctx context.Context, categoryID int64) ([]WorkTraits, error) {
	queries := librarydb.New(w.store.Read())
	rows, err := queries.ListWorkTraitsInCategory(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: traits of library %d: %w", categoryID, err)
	}
	genres, err := queries.ListWorkGenreTreesInCategory(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: genres of library %d: %w", categoryID, err)
	}
	byWork := map[int64]map[string]bool{}
	for _, genre := range genres {
		if byWork[genre.WorkID] == nil {
			byWork[genre.WorkID] = map[string]bool{}
		}
		byWork[genre.WorkID][strings.ToLower(genre.Name)] = true
	}
	traits := make([]WorkTraits, len(rows))
	for i, row := range rows {
		traits[i] = WorkTraits{
			WorkID: row.ID, Title: row.CanonicalTitle, MediaType: row.MediaType, Language: row.Language, Country: row.Country,
			AniList: row.Anilist == 1, RatingAge: row.RatingAge, Genres: byWork[row.ID],
			LeadName: row.LeadName, Matched: row.Matched == 1,
		}
	}
	return traits, nil
}

// TagsInCategories answers every tag the libraries' works carry, and every tag above one, with how many of those works
// carry it or a tag below it: what a library's tag filter offers, read from the kept counts.
func (w Works) TagsInCategories(ctx context.Context, categoryIDs []int64) ([]TagNode, error) {
	reader := librarydb.New(w.store.Read())
	var tags []TagNode
	switch len(categoryIDs) {
	case 0:
		return nil, nil
	case 1:
		rows, err := reader.ListTagCountsInCategory(ctx, categoryIDs[0])
		if err != nil {
			return nil, fmt.Errorf("library: tags of library %d: %w", categoryIDs[0], err)
		}
		for _, row := range rows {
			tags = append(tags, TagNode{ID: row.ID, Name: row.Name, ParentID: row.ParentID, GenreTree: row.GenreTree, Works: row.Works})
		}
	default:
		rows, err := reader.ListTagCountsInCategories(ctx, librarydb.ListTagCountsInCategoriesParams{
			CategoryIds: categoryIDs, CategoryIdsAgain: categoryIDs,
		})
		if err != nil {
			return nil, fmt.Errorf("library: tags of libraries %v: %w", categoryIDs, err)
		}
		for _, row := range rows {
			tags = append(tags, TagNode{ID: row.ID, Name: row.Name, ParentID: row.ParentID, GenreTree: row.GenreTree, Works: row.Works})
		}
	}
	return tags, nil
}

// KeepWorkInPlace records that the work belongs where it is: the library check stops listing it.
func (w Works) KeepWorkInPlace(ctx context.Context, workID, at int64) error {
	return w.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).KeepWork(ctx, librarydb.KeepWorkParams{WorkID: workID, KeptAt: at})
	})
}

// KeptWorkIDs lists the works the check was told to leave.
func (w Works) KeptWorkIDs(ctx context.Context) ([]int64, error) {
	ids, err := librarydb.New(w.store.Read()).ListKeptWorkIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: kept works: %w", err)
	}
	return ids, nil
}
