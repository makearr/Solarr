package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/paginate"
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
	return w.KeepWorksInPlace(ctx, []int64{workID}, at)
}

// keptChunk bounds one transaction.
const keptChunk = 200

// KeepWorksInPlace records that each work belongs where it is.
func (w Works) KeepWorksInPlace(ctx context.Context, workIDs []int64, at int64) error {
	return w.eachKept(ctx, workIDs, func(ctx context.Context, queries *librarydb.Queries, id int64) error {
		return queries.KeepWork(ctx, librarydb.KeepWorkParams{WorkID: id, KeptAt: at})
	})
}

// ForgetKeptWorks takes back those decisions, so the check may list the works again.
func (w Works) ForgetKeptWorks(ctx context.Context, workIDs []int64) error {
	return w.eachKept(ctx, workIDs, func(ctx context.Context, queries *librarydb.Queries, id int64) error {
		return queries.ForgetKeptWork(ctx, id)
	})
}

func (w Works) eachKept(ctx context.Context, workIDs []int64, apply func(context.Context, *librarydb.Queries, int64) error) error {
	for chunk := range slices.Chunk(workIDs, keptChunk) {
		err := w.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, id := range chunk {
				if err := apply(ctx, queries, id); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: kept works: %w", err)
		}
	}
	return nil
}

// KeptWork is one work the check was told to leave where it is.
type KeptWork struct {
	WorkID, CategoryID, KeptAt int64
	Title, MediaType           string
}

// ListKeptWorks answers a page of the decisions for works of the categories, newest first.
func (w Works) ListKeptWorks(ctx context.Context, categoryIDs []int64, after paginate.Cursor, limit int64) ([]KeptWork, error) {
	encoded, err := json.Marshal(categoryIDs)
	if err != nil {
		return nil, fmt.Errorf("library: kept works: %w", err)
	}
	beforeAt, beforeID := after.Bounds(true)
	rows, err := librarydb.New(w.store.Read()).ListKeptWorksOfCategories(ctx, librarydb.ListKeptWorksOfCategoriesParams{
		CategoryIds: string(encoded), BeforeAt: beforeAt, BeforeID: beforeID, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("library: kept works: %w", err)
	}
	out := make([]KeptWork, len(rows))
	for i, row := range rows {
		out[i] = KeptWork{WorkID: row.WorkID, CategoryID: row.CategoryID, KeptAt: row.KeptAt, Title: row.CanonicalTitle, MediaType: row.MediaType}
	}
	return out, nil
}

// KeptWorkIDs lists the works the check was told to leave.
func (w Works) KeptWorkIDs(ctx context.Context) ([]int64, error) {
	ids, err := librarydb.New(w.store.Read()).ListKeptWorkIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: kept works: %w", err)
	}
	return ids, nil
}
