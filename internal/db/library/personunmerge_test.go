package library_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

// personDump is every row of the tables a person merge touches, in a stable order.
func personDump(t *testing.T, opened *store.Store) []string {
	t.Helper()
	var out []string
	read := func(table string) {
		rows, err := opened.Read().QueryContext(t.Context(), "SELECT * FROM "+table)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			var line strings.Builder
			line.WriteString(table)
			for i, column := range columns {
				// Recounts and refreshes stamp the time, which no undo gives back.
				if column != "updated_at" {
					fmt.Fprintf(&line, " %s=%v", column, values[i])
				}
			}
			out = append(out, line.String())
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"person", "person_alias", "person_external_id", "credit", "tag_assignment", "favorite", "subscription", "work", "person_library"} {
		read(table)
	}
	slices.Sort(out)
	return out
}

func mergeablePair(t *testing.T) (*store.Store, library.People, int64, int64) {
	t.Helper()
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	resolve := func(provider, id, name string) int64 {
		personID, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: provider, ExternalID: id, Person: library.PersonIdentity{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		return personID
	}
	winner, loser := resolve("alpha:person", "w", "Ada Vale"), resolve("beta:person", "l", "A. Vale")
	// One work both are credited on, which the merge folds, and one only the merged person has, which it moves.
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'music', 'Invented One', 'invented one', 1, 1)`,
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (2, 'music', 'Invented Two', 'invented two', 1, 1)`,
		fmt.Sprintf(`UPDATE person SET monitored = 1 WHERE id = %d`, loser),
		`INSERT INTO tag (id, name, slug, source) VALUES (1, 'made up', 'made-up', 'user')`,
		fmt.Sprintf(`INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source) VALUES (1, 'person', %d, 'manual')`, loser),
		fmt.Sprintf(`INSERT INTO favorite (user_id, subject_type, subject_id, created_at) VALUES (1, 'person', %d, 5), (1, 'person', %d, 6)`, winner, loser),
	} {
		exec(t, opened, statement)
	}
	for _, credit := range []struct{ work, person int64 }{{1, winner}, {1, loser}, {2, loser}} {
		if err := people.AddLeadCredit(t.Context(), credit.work, credit.person, "artist"); err != nil {
			t.Fatal(err)
		}
	}
	return opened, people, winner, loser
}

func TestUnmergePerson_PutsBackExactlyWhatTheMergeMoved(t *testing.T) {
	opened, people, winner, loser := mergeablePair(t)
	before := personDump(t, opened)
	if err := people.MergePeople(t.Context(), loser, winner); err != nil {
		t.Fatal(err)
	}
	merges, err := people.PersonMerges(t.Context(), winner)
	if err != nil || len(merges) != 1 || merges[0].Name != "A. Vale" || merges[0].Reason != library.PersonMergeByHand {
		t.Fatalf("merges = %+v, %v", merges, err)
	}
	merged := personDump(t, opened)
	preview, err := people.UnmergePerson(t.Context(), winner, merges[0].ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := personDump(t, opened); !slices.Equal(got, merged) {
		t.Errorf("a preview changed the library:\n%s", strings.Join(got, "\n"))
	}
	lines, err := people.UnmergePerson(t.Context(), winner, merges[0].ID, false)
	if err != nil || !slices.Equal(lines, preview) {
		t.Fatalf("undo = %+v, %v; preview %+v", lines, err, preview)
	}
	for _, line := range lines {
		if line.Skipped != 0 {
			t.Errorf("skipped with nothing changed: %+v", line)
		}
	}
	if got := personDump(t, opened); !slices.Equal(got, before) {
		t.Errorf("after the undo:\n%s\nbefore the merge:\n%s", strings.Join(got, "\n"), strings.Join(before, "\n"))
	}
	if _, err := people.UnmergePerson(t.Context(), winner, merges[0].ID, false); !errors.Is(err, library.ErrUnmergeRefused) {
		t.Errorf("a second undo = %v", err)
	}
}

func TestUnmergePerson_LeavesWhatChangedSinceAndSaysSo(t *testing.T) {
	opened, people, winner, loser := mergeablePair(t)
	if err := people.MergePeople(t.Context(), loser, winner); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`UPDATE person_external_id SET provider = 'gamma:person' WHERE provider = 'beta:person'`,
		`DELETE FROM tag WHERE id = 1`,
		`DELETE FROM work WHERE id = 2`,
		// The folded credit's work: it cannot be put back either.
		`DELETE FROM work WHERE id = 1`,
	} {
		exec(t, opened, statement)
	}
	merges, err := people.PersonMerges(t.Context(), winner)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := people.UnmergePerson(t.Context(), winner, merges[0].ID, false)
	if err != nil {
		t.Fatal(err)
	}
	skipped := map[string]int{}
	for _, line := range lines {
		if line.Skipped > 0 {
			skipped[line.Table] = line.Skipped
		}
	}
	if skipped["person_external_id"] != 1 || skipped["credit"] != 2 || skipped["work"] == 0 {
		t.Errorf("skipped = %v of %+v", skipped, lines)
	}
}

func TestUnmergePerson_AnUndoneMergeIsNotMadeAgainByItself(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	one, other := renamed(t, people, "alpha:person", "a1", "Zela Moru", ""), renamed(t, people, "beta:person", "b1", "Zela Moru", "")
	if merged, err := people.ConvergePeople(t.Context()); err != nil || merged != 1 {
		t.Fatalf("merged %d, %v", merged, err)
	}
	winner, loser := one, other
	if !exists(t, people, one) {
		winner, loser = other, one
	}
	merges, err := people.PersonMerges(t.Context(), winner)
	if err != nil || len(merges) != 1 || merges[0].Reason != library.PersonMergeSameHuman {
		t.Fatalf("merges = %+v, %v", merges, err)
	}
	if _, err := people.UnmergePerson(t.Context(), winner, merges[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if merged, err := people.ConvergePeople(t.Context()); err != nil || merged != 0 {
		t.Errorf("merged %d again, %v", merged, err)
	}
	if err := people.MergeArtists(t.Context(), []library.ArtistMerge{{LoserID: loser, WinnerID: winner, LoserName: "Zela Moru"}}); err != nil {
		t.Fatal(err)
	}
	// The one holding the Wikidata item keeps it, and the other is not folded into them.
	if _, err := people.LinkWikidata(t.Context(), winner, "Q1"); err != nil {
		t.Fatal(err)
	}
	if survivor, err := people.LinkWikidata(t.Context(), loser, "Q1"); err != nil || survivor != loser {
		t.Errorf("linked to %d, %v", survivor, err)
	}
	if !exists(t, people, one) || !exists(t, people, other) {
		t.Fatal("an undone merge was made again")
	}
	if err := people.MergePeople(t.Context(), loser, winner); err != nil || exists(t, people, loser) {
		t.Errorf("a person's own merge = %v", err)
	}
}
