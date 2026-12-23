package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// GenreTreeTag is one tag of a genre tree's shipped tree, with the names providers give it.
type GenreTreeTag struct {
	Name     string
	Aliases  []string
	Children []GenreTreeTag
}

// shippedSource marks a tag the shipped tree created; like a provider's, a person may rename, move or merge it.
const shippedSource = "shipped"

// ErrTagMove refuses a move or merge across genre trees, or of a tag under itself.
var ErrTagMove = errors.New("library: a tag moves only within its genre tree, never under itself")

// genreTreeSlug is a tag's unique key: a genre tree's tags carry its key, a free label none.
func genreTreeSlug(genreTree, name string) string {
	slug := slugify(name)
	if genreTree == "" || slug == "" {
		return slug
	}
	return genreTree + "/" + slug
}

// SeedGenreTree applies a genre tree's shipped tree once per version: missing tags are created, a provider's tag of the
// same name or alias joins the shipped one, and every tag still without a parent goes under the tag its name ends with.
func (p People) SeedGenreTree(ctx context.Context, genreTree string, version int64, tree []GenreTreeTag) error {
	seeded, err := librarydb.New(p.store.Read()).GetGenreTreeSeed(ctx, genreTree)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("library: genre tree %s: %w", genreTree, err)
	}
	if err == nil && seeded >= version {
		return nil
	}
	owners := map[string]int{}
	var count func(nodes []GenreTreeTag)
	count = func(nodes []GenreTreeTag) {
		for _, node := range nodes {
			for _, alias := range node.Aliases {
				owners[slugify(alias)]++
			}
			count(node.Children)
		}
	}
	count(tree)
	var seed func(queries *librarydb.Queries, nodes []GenreTreeTag, parentID int64) error
	seed = func(queries *librarydb.Queries, nodes []GenreTreeTag, parentID int64) error {
		for _, node := range nodes {
			tag, err := queries.GetTagBySlug(ctx, genreTreeSlug(genreTree, node.Name))
			switch {
			case errors.Is(err, sql.ErrNoRows):
				id, err := createTag(ctx, queries, node.Name, genreTree, shippedSource, parentID)
				if errors.Is(err, ErrTagBlocked) {
					continue
				}
				if err != nil {
					return err
				}
				tag.ID = id
			case err != nil:
				return err
			default:
				if tag.Source != userTagSource && tag.Name != node.Name {
					if err := queries.SetTagName(ctx, librarydb.SetTagNameParams{Name: node.Name, Slug: tag.Slug, ID: tag.ID}); err != nil {
						return err
					}
				}
				if !tag.ParentID.Valid && parentID != 0 {
					if err := moveTag(ctx, queries, tag.ID, parentID); err != nil {
						return err
					}
				}
			}
			for _, alias := range node.Aliases {
				if err := queries.AddTagAlias(ctx, librarydb.AddTagAliasParams{TagID: tag.ID, Alias: slugify(alias)}); err != nil {
					return err
				}
				if owners[slugify(alias)] == 1 {
					if err := absorbAliasTag(ctx, queries, genreTree, alias, tag.ID); err != nil {
						return err
					}
				}
			}
			if err := seed(queries, node.Children, tag.ID); err != nil {
				return err
			}
		}
		return nil
	}
	// One write per top-level genre keeps each within the bulk-write budget.
	for _, top := range tree {
		err := p.store.Write(ctx, store.PrioBulk, func(_ context.Context, tx *sql.Tx) error {
			return seed(librarydb.New(tx), []GenreTreeTag{top}, 0)
		})
		if err != nil {
			return fmt.Errorf("library: seed genre tree %s: %w", genreTree, err)
		}
	}
	if err := p.tidyGenreTree(ctx, genreTree); err != nil {
		return err
	}
	// Recorded last, so a run stopped half way is made up at the next start.
	err = p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetGenreTreeSeed(ctx, librarydb.SetGenreTreeSeedParams{Key: genreTree, SeededVersion: version})
	})
	if err != nil {
		return fmt.Errorf("library: seed genre tree %s: %w", genreTree, err)
	}
	return nil
}

// tidyGenreTree spells each provider's genre as the shipped tree does and puts each parentless one under the tag its
// name ends with, a page at a time.
func (p People) tidyGenreTree(ctx context.Context, genreTree string) error {
	tags, err := librarydb.New(p.store.Read()).ListTagsOfGenreTree(ctx, genreTree)
	if err != nil {
		return fmt.Errorf("library: tags of %s: %w", genreTree, err)
	}
	for start := 0; start < len(tags); start += tagPageSize {
		page := tags[start:min(start+tagPageSize, len(tags))]
		err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, tag := range page {
				if tag.Source != userTagSource && tag.Source != shippedSource && titleWords(tag.Name) != tag.Name {
					if err := queries.SetTagName(ctx, librarydb.SetTagNameParams{Name: titleWords(tag.Name), Slug: tag.Slug, ID: tag.ID}); err != nil {
						return err
					}
				}
				if tag.ParentID.Valid {
					continue
				}
				parentID, err := suffixParent(ctx, queries, genreTree, tag.Slug)
				if err != nil {
					return err
				}
				if parentID != 0 {
					if err := moveTag(ctx, queries, tag.ID, parentID); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: place tags of %s: %w", genreTree, err)
		}
	}
	return nil
}

// tagPageSize bounds one write over tags (CLAUDE.md: bulk work in 200-row chunks).
const tagPageSize = 200

// absorbAliasTag merges a provider's tag named like an alias ("pop music") into the shipped tag the alias belongs to.
func absorbAliasTag(ctx context.Context, queries *librarydb.Queries, genreTree, alias string, intoID int64) error {
	other, err := queries.GetTagBySlug(ctx, genreTreeSlug(genreTree, alias))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if other.ID == intoID || other.Source == userTagSource {
		return nil
	}
	inside, err := queries.IsTagInSubtree(ctx, librarydb.IsTagInSubtreeParams{TagID: other.ID, CandidateID: intoID})
	if err != nil || inside > 0 {
		return err
	}
	return mergeTag(ctx, queries, other, intoID)
}

// suffixParent is the genre tree's tag whose name is the longest whole-word ending of slug's, 0 when none.
func suffixParent(ctx context.Context, queries *librarydb.Queries, genreTree, slug string) (int64, error) {
	words := strings.Split(strings.TrimPrefix(slug, genreTree+"/"), "-")
	for start := 1; start < len(words); start++ {
		ending := strings.Join(words[start:], "-")
		parent, err := queries.GetTagBySlug(ctx, genreTree+"/"+ending)
		if err == nil {
			return parent.ID, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		aliased, err := queries.ListTagsByAlias(ctx, librarydb.ListTagsByAliasParams{Alias: ending, GenreTree: genreTree})
		if err != nil {
			return 0, err
		}
		if len(aliased) == 1 {
			return aliased[0], nil
		}
	}
	return 0, nil
}

// ErrTagBlocked refuses a tag an administrator blocked.
var ErrTagBlocked = errors.New("library: that tag is blocked")

// createTag adds a tag under parentID (0 for none) with its closure rows; a blocked name is ErrTagBlocked.
func createTag(ctx context.Context, queries *librarydb.Queries, name, genreTree, source string, parentID int64) (int64, error) {
	blocked, err := queries.IsTagBlocked(ctx, genreTreeSlug(genreTree, name))
	if err != nil {
		return 0, err
	}
	if blocked > 0 {
		return 0, ErrTagBlocked
	}
	tag, err := queries.CreateTag(ctx, librarydb.CreateTagParams{
		Name: name, Slug: genreTreeSlug(genreTree, name), Source: source, GenreTree: genreTree,
		ParentID: sql.NullInt64{Int64: parentID, Valid: parentID != 0},
	})
	if err != nil {
		return 0, fmt.Errorf("create tag %q: %w", name, err)
	}
	if err := queries.AddTagSelfClosure(ctx, librarydb.AddTagSelfClosureParams{AncestorID: tag.ID, DescendantID: tag.ID}); err != nil {
		return 0, fmt.Errorf("self closure: %w", err)
	}
	if parentID != 0 {
		if err := queries.AddTagClosure(ctx, librarydb.AddTagClosureParams{DescendantID: tag.ID, ParentID: parentID}); err != nil {
			return 0, fmt.Errorf("closure: %w", err)
		}
	}
	return tag.ID, nil
}

// resolveGenre is the genre tree's tags a provider genre names: by alias, then by name, else (unless knownOnly) a new
// tag placed under the tag its name ends with.
func resolveGenre(ctx context.Context, queries *librarydb.Queries, genreTree, name, source string, knownOnly bool) ([]int64, error) {
	ids, err := queries.ListTagsByAlias(ctx, librarydb.ListTagsByAliasParams{Alias: slugify(name), GenreTree: genreTree})
	if err != nil || len(ids) > 0 {
		return ids, err
	}
	slug := genreTreeSlug(genreTree, name)
	existing, err := queries.GetTagBySlug(ctx, slug)
	if err == nil {
		return []int64{existing.ID}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if knownOnly {
		return nil, nil
	}
	parentID := int64(0)
	if genreTree != "" {
		if parentID, err = suffixParent(ctx, queries, genreTree, slug); err != nil {
			return nil, err
		}
	}
	if genreTree != "" {
		name = titleWords(name)
	}
	id, err := createTag(ctx, queries, name, genreTree, source, parentID)
	if errors.Is(err, ErrTagBlocked) {
		return nil, nil
	}
	return []int64{id}, err
}

// titleWords capitalises each word of a provider's genre ("dance-pop" to "Dance-Pop"), as the shipped tree is spelled;
// the slug, and so every match, is unchanged.
func titleWords(name string) string {
	runes := []rune(name)
	for i, r := range runes {
		if i == 0 || runes[i-1] == ' ' || runes[i-1] == '-' {
			runes[i] = unicode.ToUpper(r)
		}
	}
	return string(runes)
}

// assignGenres adds genres to the work's tags of the genre tree, as source; a refresh never removes one, only a person does.
// With knownOnly a genre the tree does not hold is dropped.
func assignGenres(ctx context.Context, queries *librarydb.Queries, workID int64, genreTree, source string, genres []string, knownOnly bool) error {
	for _, genre := range genres {
		ids, err := resolveGenre(ctx, queries, genreTree, genre, source, knownOnly)
		if err != nil {
			return fmt.Errorf("genre %q: %w", genre, err)
		}
		for _, id := range ids {
			if err := queries.AssignTag(ctx, librarydb.AssignTagParams{TagID: id, SubjectType: "work", SubjectID: workID, Source: source}); err != nil {
				return fmt.Errorf("assign genre %q: %w", genre, err)
			}
		}
	}
	return nil
}

// ConvertClassificationGenres moves genres stored before they were tags into the genre tree genreTreeOf answers for
// the work's media type, a page of works at a time; it answers how many works it converted.
func (p People) ConvertClassificationGenres(ctx context.Context, genreTreeOf func(mediaType string) string) (int, error) {
	converted := 0
	for {
		rows, err := librarydb.New(p.store.Read()).ListClassificationGenres(ctx, tagPageSize)
		if err != nil {
			return converted, fmt.Errorf("library: genres to convert: %w", err)
		}
		if len(rows) == 0 {
			return converted, nil
		}
		err = p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for start := 0; start < len(rows); {
				end := start
				for end < len(rows) && rows[end].WorkID == rows[start].WorkID {
					end++
				}
				var genres []string
				for _, row := range rows[start:end] {
					genres = append(genres, row.Value)
				}
				genreTree := genreTreeOf(rows[start].MediaType)
				if genreTree != "" {
					if err := assignGenres(ctx, queries, rows[start].WorkID, genreTree, rows[start].Source, genres, false); err != nil {
						return err
					}
				}
				if err := queries.ClearClassificationGenres(ctx, rows[start].WorkID); err != nil {
					return err
				}
				converted++
				start = end
			}
			return nil
		})
		if err != nil {
			return converted, fmt.Errorf("library: convert genres: %w", err)
		}
	}
}

// TagNode is one tag of the tree as the Tags page shows it.
type TagNode struct {
	ID        int64
	Name      string
	ParentID  int64
	GenreTree string
	Source    string
	Works     int64
	Aliases   []string
}

// TagTree answers every tag of a genre tree ("*" for all), by name, with its aliases and how many works carry it.
func (p People) TagTree(ctx context.Context, genreTree string) ([]TagNode, error) {
	queries := librarydb.New(p.store.Read())
	rows, err := queries.ListTagTree(ctx, genreTree)
	if err != nil {
		return nil, fmt.Errorf("library: tag tree: %w", err)
	}
	aliases, err := queries.ListTagAliases(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: tag aliases: %w", err)
	}
	byTag := map[int64][]string{}
	for _, alias := range aliases {
		byTag[alias.TagID] = append(byTag[alias.TagID], alias.Alias)
	}
	nodes := make([]TagNode, len(rows))
	for i, row := range rows {
		nodes[i] = TagNode{
			ID: row.ID, Name: row.Name, ParentID: row.ParentID.Int64, GenreTree: row.GenreTree, Source: row.Source,
			Works: row.Works, Aliases: byTag[row.ID],
		}
	}
	return nodes, nil
}

// CreateTag adds a person's tag to a genre tree ("" for a free label) under parentID (0 for none).
func (p People) CreateTag(ctx context.Context, name, genreTree string, parentID int64) (int64, error) {
	name = strings.TrimSpace(name)
	if slugify(name) == "" {
		return 0, fmt.Errorf("library: create tag: %w", ErrTagName)
	}
	var id int64
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if _, err := queries.GetTagBySlug(ctx, genreTreeSlug(genreTree, name)); err == nil {
			return ErrTagExists
		}
		if parentID != 0 {
			parent, err := queries.GetTag(ctx, parentID)
			if err != nil {
				return err
			}
			if parent.GenreTree != genreTree {
				return ErrTagMove
			}
		}
		created, err := createTag(ctx, queries, name, genreTree, userTagSource, parentID)
		id = created
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("library: create tag %q: %w", name, err)
	}
	return id, nil
}

// ErrTagName refuses a tag name without a letter or digit.
var ErrTagName = errors.New("library: a tag name needs a letter or digit")

// EditTag renames a tag and puts it under parentID (0 for the top); a provider's tag keeps its old name as an alias,
// so the next refresh finds it again.
func (p People) EditTag(ctx context.Context, id int64, name string, parentID int64) error {
	name = strings.TrimSpace(name)
	if slugify(name) == "" {
		return fmt.Errorf("library: edit tag %d: %w", id, ErrTagName)
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		tag, err := queries.GetTag(ctx, id)
		if err != nil {
			return err
		}
		if name != tag.Name {
			slug := genreTreeSlug(tag.GenreTree, name)
			if existing, err := queries.GetTagBySlug(ctx, slug); err == nil && existing.ID != id {
				return ErrTagExists
			}
			if tag.Source != userTagSource {
				if err := queries.AddTagAlias(ctx, librarydb.AddTagAliasParams{TagID: id, Alias: slugify(tag.Name)}); err != nil {
					return err
				}
			}
			if err := queries.SetTagName(ctx, librarydb.SetTagNameParams{Name: name, Slug: slug, ID: id}); err != nil {
				return err
			}
		}
		if parentID != tag.ParentID.Int64 {
			return moveTagChecked(ctx, queries, tag, parentID)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: edit tag %d: %w", id, err)
	}
	return nil
}

// moveTagChecked moves tag under parentID after refusing another genre tree or its own subtree.
func moveTagChecked(ctx context.Context, queries *librarydb.Queries, tag librarydb.Tag, parentID int64) error {
	if parentID != 0 {
		parent, err := queries.GetTag(ctx, parentID)
		if err != nil {
			return err
		}
		inside, err := queries.IsTagInSubtree(ctx, librarydb.IsTagInSubtreeParams{TagID: tag.ID, CandidateID: parentID})
		if err != nil {
			return err
		}
		if parent.GenreTree != tag.GenreTree || inside > 0 {
			return ErrTagMove
		}
	}
	return moveTag(ctx, queries, tag.ID, parentID)
}

// moveTag puts a tag and its subtree under parentID (0 for the top), the closure following.
func moveTag(ctx context.Context, queries *librarydb.Queries, id, parentID int64) error {
	if err := queries.CutTagSubtree(ctx, id); err != nil {
		return fmt.Errorf("cut subtree: %w", err)
	}
	if err := queries.SetTagParentColumn(ctx, librarydb.SetTagParentColumnParams{
		ParentID: sql.NullInt64{Int64: parentID, Valid: parentID != 0}, ID: id,
	}); err != nil {
		return fmt.Errorf("set parent: %w", err)
	}
	if parentID == 0 {
		return nil
	}
	if err := queries.JoinTagSubtree(ctx, librarydb.JoinTagSubtreeParams{ParentID: parentID, TagID: id}); err != nil {
		return fmt.Errorf("join subtree: %w", err)
	}
	return nil
}

// MergeTag folds one tag into another of the same genre tree: its works, aliases and children move over and its name
// becomes an alias, so a provider naming it later lands on the kept tag.
func (p People) MergeTag(ctx context.Context, fromID, intoID int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		from, err := queries.GetTag(ctx, fromID)
		if err != nil {
			return err
		}
		into, err := queries.GetTag(ctx, intoID)
		if err != nil {
			return err
		}
		inside, err := queries.IsTagInSubtree(ctx, librarydb.IsTagInSubtreeParams{TagID: fromID, CandidateID: intoID})
		if err != nil {
			return err
		}
		if from.GenreTree != into.GenreTree || inside > 0 {
			return ErrTagMove
		}
		return mergeTag(ctx, queries, from, intoID)
	})
	if err != nil {
		return fmt.Errorf("library: merge tag %d into %d: %w", fromID, intoID, err)
	}
	return nil
}

// mergeTag moves from's children, works and aliases to intoID, adds its name as an alias and deletes it.
func mergeTag(ctx context.Context, queries *librarydb.Queries, from librarydb.Tag, intoID int64) error {
	children, err := queries.ListTagChildren(ctx, sql.NullInt64{Int64: from.ID, Valid: true})
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := moveTag(ctx, queries, child, intoID); err != nil {
			return err
		}
	}
	if err := queries.MoveTagAssignments(ctx, librarydb.MoveTagAssignmentsParams{IntoID: intoID, FromID: from.ID}); err != nil {
		return err
	}
	if err := queries.MergeTagReleaseFiltersInto(ctx, librarydb.MergeTagReleaseFiltersIntoParams{
		IntoID: sql.NullInt64{Int64: intoID, Valid: true}, FromID: sql.NullInt64{Int64: from.ID, Valid: true},
	}); err != nil {
		return err
	}
	if err := queries.MergeTagIndexersInto(ctx, librarydb.MergeTagIndexersIntoParams{IntoID: intoID, FromID: from.ID}); err != nil {
		return err
	}
	if err := queries.MergeTagProfilesInto(ctx, librarydb.MergeTagProfilesIntoParams{IntoID: intoID, FromID: from.ID}); err != nil {
		return err
	}
	if err := queries.MergeTagWebhooksInto(ctx, librarydb.MergeTagWebhooksIntoParams{IntoID: intoID, FromID: from.ID}); err != nil {
		return err
	}
	if err := queries.MoveTagAliases(ctx, librarydb.MoveTagAliasesParams{IntoID: intoID, FromID: from.ID}); err != nil {
		return err
	}
	if err := queries.AddTagAlias(ctx, librarydb.AddTagAliasParams{TagID: intoID, Alias: slugify(from.Name)}); err != nil {
		return err
	}
	_, err = queries.DeleteTag(ctx, from.ID)
	return err
}

// DeleteTag removes a tag and takes it off every work; its children move up to its parent. A provider's genre comes
// back with the next refresh unless merged instead.
func (p People) DeleteTag(ctx context.Context, id int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return deleteTag(ctx, librarydb.New(tx), id)
	})
	if err != nil {
		return fmt.Errorf("library: delete tag %d: %w", id, err)
	}
	return nil
}

func deleteTag(ctx context.Context, queries *librarydb.Queries, id int64) error {
	tag, err := queries.GetTag(ctx, id)
	if err != nil {
		return err
	}
	children, err := queries.ListTagChildren(ctx, sql.NullInt64{Int64: id, Valid: true})
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := moveTag(ctx, queries, child, tag.ParentID.Int64); err != nil {
			return err
		}
	}
	_, err = queries.DeleteTag(ctx, id)
	return err
}

// TagName answers a tag's name; false when there is no such tag.
func (p People) TagName(ctx context.Context, id int64) (string, bool, error) {
	tag, err := librarydb.New(p.store.Read()).GetTag(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("library: tag %d: %w", id, err)
	}
	return tag.Name, true, nil
}

// MergedInto answers the one tag a tag that no longer exists was merged into, found by its name living on as an alias;
// found is false while the tag still exists, and when the name names no tag or several.
func (p People) MergedInto(ctx context.Context, id int64, name string) (intoID int64, intoName string, found bool, err error) {
	queries := librarydb.New(p.store.Read())
	if _, err := queries.GetTag(ctx, id); err == nil {
		return 0, "", false, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, fmt.Errorf("library: tag %d: %w", id, err)
	}
	candidates, err := queries.ListTagsByAliasAnyTree(ctx, slugify(name))
	if err != nil {
		return 0, "", false, fmt.Errorf("library: tags aliased %q: %w", name, err)
	}
	if len(candidates) != 1 {
		return 0, "", false, nil
	}
	return candidates[0].ID, candidates[0].Name, true, nil
}

// WorksCarryingAnyTag answers which of the works carry one of the tags or one below it, one read per chunk of works.
func (p People) WorksCarryingAnyTag(ctx context.Context, workIDs, tagIDs []int64) (map[int64]bool, error) {
	carrying := map[int64]bool{}
	if len(tagIDs) == 0 {
		return carrying, nil
	}
	for chunk := range slices.Chunk(unique(workIDs), pendingChunk) {
		works, workArguments, _ := membershipFragment("ta.subject_id IN (%s)", chunk)
		tags, tagArguments, _ := membershipFragment("tc.ancestor_id IN (%s)", tagIDs)
		ids, err := p.readIDs(ctx,
			`SELECT DISTINCT ta.subject_id FROM tag_assignment ta JOIN tag_closure tc ON tc.descendant_id = ta.tag_id
			 WHERE ta.subject_type = 'work' AND `+works+` AND `+tags, append(workArguments, tagArguments...))
		if err != nil {
			return nil, fmt.Errorf("library: tags of %d works: %w", len(chunk), err)
		}
		for _, id := range ids {
			carrying[id] = true
		}
	}
	return carrying, nil
}

// BlockedTag is a tag an administrator blocked.
type BlockedTag struct {
	Name, GenreTree string
	BlockedAt       int64
}

// BlockTag removes a tag from every item and refuses it from then on, under its own name and each alias; at is when.
func (p People) BlockTag(ctx context.Context, id, at int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		tag, err := queries.GetTag(ctx, id)
		if err != nil {
			return err
		}
		aliases, err := queries.ListAliasesOfTag(ctx, id)
		if err != nil {
			return err
		}
		slugs := []string{tag.Slug}
		for _, alias := range aliases {
			slugs = append(slugs, genreTreeSlug(tag.GenreTree, alias))
		}
		for _, slug := range slugs {
			if err := queries.BlockTagSlug(ctx, librarydb.BlockTagSlugParams{Slug: slug, Name: tag.Name, GenreTree: tag.GenreTree, BlockedAt: at}); err != nil {
				return err
			}
		}
		return deleteTag(ctx, queries, id)
	})
	if err != nil {
		return fmt.Errorf("library: block tag %d: %w", id, err)
	}
	return nil
}

// BlockedTags lists the blocked tags by name, each once.
func (p People) BlockedTags(ctx context.Context) ([]BlockedTag, error) {
	rows, err := librarydb.New(p.store.Read()).ListBlockedTags(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: list blocked tags: %w", err)
	}
	var tags []BlockedTag
	seen := map[string]bool{}
	for _, row := range rows {
		key := row.GenreTree + "/" + row.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		tags = append(tags, BlockedTag{Name: row.Name, GenreTree: row.GenreTree, BlockedAt: row.BlockedAt})
	}
	return tags, nil
}

// UnblockTag lets a tag be created again; a provider's genre comes back at the next refresh.
func (p People) UnblockTag(ctx context.Context, name, genreTree string) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UnblockTagSlugs(ctx, librarydb.UnblockTagSlugsParams{Name: name, GenreTree: genreTree})
	})
	if err != nil {
		return fmt.Errorf("library: unblock tag %q: %w", name, err)
	}
	return nil
}
