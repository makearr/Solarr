package library_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

// liveTagsInCategories is the count the kept one replaces, read live: the oracle every kept count must equal.
func liveTagsInCategories(t *testing.T, opened *store.Store, categoryIDs []int64) []library.TagNode {
	t.Helper()
	marks := strings.TrimSuffix(strings.Repeat("?,", len(categoryIDs)), ",")
	arguments := make([]any, len(categoryIDs))
	for i, id := range categoryIDs {
		arguments[i] = id
	}
	rows, err := opened.Read().QueryContext(t.Context(),
		"SELECT t.id, t.name, COALESCE(t.parent_id, 0), t.genre_tree, COUNT(DISTINCT a.subject_id)"+
			" FROM tag_assignment a JOIN tag_closure c ON c.descendant_id = a.tag_id JOIN tag t ON t.id = c.ancestor_id"+
			" WHERE a.subject_type = 'work' AND a.subject_id IN (SELECT d.work_id FROM desired_item d WHERE d.category_id IN ("+marks+"))"+
			" GROUP BY t.id ORDER BY t.name COLLATE NOCASE, t.id", arguments...)
	if err != nil {
		t.Fatalf("live tag count: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var tags []library.TagNode
	for rows.Next() {
		var tag library.TagNode
		if err := rows.Scan(&tag.ID, &tag.Name, &tag.ParentID, &tag.GenreTree, &tag.Works); err != nil {
			t.Fatal(err)
		}
		tags = append(tags, tag)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return tags
}

// int64s reads one integer column.
func int64s(t *testing.T, opened *store.Store, query string, arguments ...any) []int64 {
	t.Helper()
	rows, err := opened.Read().QueryContext(t.Context(), query, arguments...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var values []int64
	for rows.Next() {
		var value int64
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return values
}

// exec runs one statement in a write transaction and answers how many rows it changed.
func exec(t *testing.T, opened *store.Store, query string, arguments ...any) int64 {
	t.Helper()
	var changed int64
	if err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, query, arguments...)
		if err != nil {
			return err
		}
		changed, err = result.RowsAffected()
		return err
	}); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return changed
}

var tagCountLibrarySets = [][]int64{{1}, {2}, {3}, {1, 2}, {2, 3}, {1, 2, 3}}

// assertTagCountsLive compares the kept counts of every library set with the live count, whole values.
func assertTagCountsLive(t *testing.T, opened *store.Store, works library.Works, during string) {
	t.Helper()
	for _, set := range tagCountLibrarySets {
		kept, err := works.TagsInCategories(t.Context(), set)
		if err != nil {
			t.Fatal(err)
		}
		if live := liveTagsInCategories(t, opened, set); !reflect.DeepEqual(kept, live) {
			t.Fatalf("after %s, libraries %v: kept %+v, live %+v", during, set, kept, live)
		}
	}
	if negative := int64s(t, opened, "SELECT COUNT(*) FROM category_tag_count WHERE works < 0"); negative[0] != 0 {
		t.Fatalf("after %s: %d kept counts below zero", during, negative[0])
	}
}

// Random sequences of every writer of tags, their tree and the works' libraries leave the kept counts equal to a
// live count, for one library and for several sharing works.
func TestTagCounts_EqualTheLiveCountThroughEveryWriter(t *testing.T) {
	for seed := range uint64(12) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			opened, _ := newLibrary(t)
			people, identity, works := library.NewPeople(opened), library.NewIdentity(opened), library.NewWorks(opened)
			merges := library.NewCategoryMerges(opened)
			ctx := t.Context()
			random := rand.New(rand.NewPCG(seed, 7))
			if err := people.SeedGenreTree(ctx, "music", 1, musicTree); err != nil {
				t.Fatal(err)
			}
			var held []int64
			for i := range 6 {
				held = append(held, createWork(t, opened, "music", fmt.Sprintf("Invented Album %d", i)).ID)
			}
			pick := func(values []int64) int64 { return values[random.IntN(len(values))] }
			for step := range 90 {
				tags := int64s(t, opened, "SELECT id FROM tag ORDER BY id")
				names := map[int64]string{}
				for _, id := range tags {
					name, _, err := people.TagName(ctx, id)
					if err != nil {
						t.Fatal(err)
					}
					names[id] = name
				}
				work := pick(held)
				var during string
				switch operation := random.IntN(18); operation {
				case 0:
					during = "create a tag"
					parent := int64(0)
					if random.IntN(3) > 0 {
						parent = pick(tags)
					}
					if _, err := people.CreateTag(ctx, fmt.Sprintf("Invented Genre %d", step), "music", parent); err != nil && !errors.Is(err, library.ErrTagExists) && !errors.Is(err, library.ErrTagMove) {
						t.Fatal(err)
					}
				case 1, 2, 3:
					during = "assign genres"
					links := []library.GenreLink{{Name: names[pick(tags)]}, {Name: names[pick(tags)]}}
					if random.IntN(6) == 0 {
						links = append(links, library.GenreLink{Name: fmt.Sprintf("Unheard Genre %d", step)})
					}
					source := []string{library.GenreSourceMusicBrainz, library.GenreSourceWikidata}[random.IntN(2)]
					if err := people.AssignGenresFrom(ctx, work, "music", source, links); err != nil {
						t.Fatal(err)
					}
				case 4:
					during = "clear a source's genres"
					if err := people.ClearGenresFrom(ctx, work, library.GenreSourceMusicBrainz); err != nil {
						t.Fatal(err)
					}
				case 5, 6:
					during = "want a work in a library"
					createDesiredInCategory(t, opened, work, 1+random.Int64N(3))
				case 7:
					during = "drop a wanted item"
					exec(t, opened, "DELETE FROM desired_item WHERE id IN (SELECT id FROM desired_item ORDER BY random() LIMIT 1)")
				case 8:
					during = "move an item to another library"
					exec(t, opened, "UPDATE desired_item SET category_id = ? WHERE id IN (SELECT id FROM desired_item WHERE work_id = ? LIMIT 1)", 1+random.Int64N(3), work)
				case 9:
					during = "rename and move a tag"
					parent := int64(0)
					if random.IntN(2) == 0 {
						parent = pick(tags)
					}
					tag := pick(tags)
					if err := people.EditTag(ctx, tag, names[tag]+" Renamed", parent); err != nil && !errors.Is(err, library.ErrTagExists) && !errors.Is(err, library.ErrTagMove) {
						t.Fatal(err)
					}
				case 10:
					during = "merge tags"
					if from, into := pick(tags), pick(tags); from == into {
						during = "merge a tag into itself, refused"
					} else if err := people.MergeTag(ctx, from, into); err != nil && !errors.Is(err, library.ErrTagMove) {
						t.Fatal(err)
					}
				case 11:
					during = "delete a tag"
					if len(tags) > 3 {
						if err := people.DeleteTag(ctx, pick(tags)); err != nil {
							t.Fatal(err)
						}
					}
				case 12:
					during = "merge works"
					if keep := pick(held); keep != work && len(held) > 3 {
						if _, err := identity.MergeWork(ctx, work, keep); err != nil {
							t.Fatal(err)
						}
						held = removeID(held, work)
						held = append(held, createWork(t, opened, "music", fmt.Sprintf("Invented Single %d", step)).ID)
					}
				case 13:
					during = "merge libraries"
					from := 1 + random.Int64N(3)
					if _, err := merges.Merge(ctx, from, 1+from%3); err != nil {
						t.Fatal(err)
					}
				case 14:
					during = "rewrite assignments in place"
					exec(t, opened, "UPDATE OR IGNORE tag_assignment SET subject_id = ? WHERE subject_type = 'work' AND subject_id = ?", pick(held), work)
					exec(t, opened, "UPDATE OR IGNORE tag_assignment SET tag_id = ?, subject_type = ? WHERE subject_id = ? AND tag_id = ?",
						pick(tags), []string{"work", "person"}[random.IntN(2)], work, pick(tags))
				case 16:
					during = "tag a person whose id a work also has"
					exec(t, opened, "INSERT OR IGNORE INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (?, 'person', ?, 'user')", pick(tags), work)
				case 17:
					during = "untag a person whose id a work also has"
					exec(t, opened, "DELETE FROM tag_assignment WHERE subject_type = 'person' AND subject_id = ?", work)
				case 15:
					during = "rewrite a closure row in place, then back"
					paths := int64s(t, opened, "SELECT ancestor_id * 1000000 + descendant_id FROM tag_closure ORDER BY ancestor_id, descendant_id")
					path, other := pick(paths), pick(tags)
					ancestor, descendant := path/1000000, path%1000000
					if exec(t, opened, "UPDATE OR IGNORE tag_closure SET ancestor_id = ? WHERE ancestor_id = ? AND descendant_id = ?", other, ancestor, descendant) == 1 {
						assertTagCountsLive(t, opened, works, during)
						exec(t, opened, "UPDATE tag_closure SET ancestor_id = ? WHERE ancestor_id = ? AND descendant_id = ?", ancestor, other, descendant)
					}
				}
				assertTagCountsLive(t, opened, works, fmt.Sprintf("step %d, %s", step, during))
			}
			drifts, err := library.NewTagCounts(opened).Reconcile(ctx)
			if err != nil || len(drifts) != 0 {
				t.Errorf("Reconcile after the sequence = %+v, %v; want no drift", drifts, err)
			}
		})
	}
}

func removeID(ids []int64, gone int64) []int64 {
	var kept []int64
	for _, id := range ids {
		if id != gone {
			kept = append(kept, id)
		}
	}
	return kept
}

// A count a writer missed is found, corrected by its difference, and every emptied count is dropped, more than one chunk of them.
func TestTagCounts_ReconcileRepairsDrift(t *testing.T) {
	opened, _ := newLibrary(t)
	people, works := library.NewPeople(opened), library.NewWorks(opened)
	if err := people.SeedGenreTree(t.Context(), "music", 1, musicTree); err != nil {
		t.Fatal(err)
	}
	loud := createWork(t, opened, "music", "Loud")
	if err := people.AssignGenres(t.Context(), loud.ID, "music", []library.GenreLink{{Name: "Metal"}}); err != nil {
		t.Fatal(err)
	}
	createDesiredInCategory(t, opened, loud.ID, 1)
	metal := int64s(t, opened, "SELECT id FROM tag WHERE name = 'Metal'")[0]
	rock := int64s(t, opened, "SELECT id FROM tag WHERE name = 'Rock'")[0]
	hipHop := int64s(t, opened, "SELECT id FROM tag WHERE name = 'Hip Hop'")[0]
	exec(t, opened, "UPDATE category_tag_count SET works = 5 WHERE category_id = 1 AND tag_id = ?", metal)
	exec(t, opened, "DELETE FROM category_tag_count WHERE category_id = 1 AND tag_id = ?", rock)
	exec(t, opened, "INSERT INTO category_tag_count (category_id, tag_id, works) VALUES (2, ?, 3), (3, ?, 0)", hipHop, hipHop)
	exec(t, opened, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 450)"+
		" INSERT INTO category_tag_count (category_id, tag_id, works) SELECT 3, 100000 + i, 0 FROM n")

	drifts, err := library.NewTagCounts(opened).Reconcile(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []library.TagCountDrift{
		{CategoryID: 1, TagID: metal, Was: 5, Now: 1},
		{CategoryID: 1, TagID: rock, Was: 0, Now: 1},
		{CategoryID: 2, TagID: hipHop, Was: 3, Now: 0},
	}
	if !reflect.DeepEqual(drifts, want) {
		t.Errorf("drifts = %+v, want %+v", drifts, want)
	}
	assertTagCountsLive(t, opened, works, "reconcile")
	if rows := int64s(t, opened, "SELECT COUNT(*) FROM category_tag_count WHERE works = 0"); rows[0] != 0 {
		t.Errorf("%d empty counts kept, want them dropped", rows[0])
	}
	if again, err := library.NewTagCounts(opened).Reconcile(t.Context()); err != nil || len(again) != 0 {
		t.Errorf("second Reconcile = %+v, %v; want nothing", again, err)
	}
}
