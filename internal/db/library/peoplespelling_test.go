package library_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestMergeSpellings(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	// Keyed as a book source keys them: lower case, dots gone.
	add := func(key, name, born string) int64 {
		id, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: "book:person", ExternalID: key, Person: library.PersonIdentity{Name: name, Born: born}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	merge := func(keys ...string) int {
		merged, err := people.MergeSpellings(t.Context(), "book:person", keys, parsebook.WriterKey)
		if err != nil {
			t.Fatal(err)
		}
		return merged
	}
	dotted, joined := add("j k marrow", "J. K. Marrow", ""), add("jk marrow", "JK Marrow", "")
	exec(t, opened, fmt.Sprintf(`UPDATE person SET monitored = 1 WHERE id = %d`, joined))
	// Same words, other people: ids of one provider differ, births differ, a suffix, a short name.
	add("a b quell", "A. B. Quell", "")
	add("ab quell", "Ab Quell", "")
	first, second := add("r t vale", "R. T. Vale", ""), add("rt vale", "RT Vale", "")
	for id, external := range map[int64]string{first: "OL1A", second: "OL2A"} {
		exec(t, opened, fmt.Sprintf(`INSERT INTO person_external_id (provider, external_id, person_id) VALUES ('openlibrary:author', '%s', %d)`, external, id))
	}
	add("m n ford", "M. N. Ford", "1901")
	add("mn ford", "MN Ford", "1950")
	add("john stone", "John Stone", "")
	add("john stone jr", "John Stone Jr.", "")
	if got := merge("j k marrow", "a b quell", "ab quell", "r t vale", "m n ford", "john stone", "nobody here"); got != 1 {
		t.Fatalf("merged %d, want the one pair", got)
	}
	person, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: "book:person", ExternalID: "j k marrow", Person: library.PersonIdentity{Name: "J. K. Marrow"}})
	if err != nil || person != joined {
		t.Fatalf("the other spelling resolves to %d, want the followed %d (%v)", person, joined, err)
	}
	aliases := column(t, opened, fmt.Sprintf(`SELECT alias FROM person_alias WHERE person_id = %d`, joined))
	if !slices.Equal(aliases, []string{"J. K. Marrow"}) {
		t.Errorf("aliases %q", aliases)
	}
	// Undone, it stays undone.
	merges, err := people.PersonMerges(t.Context(), joined)
	if err != nil || len(merges) != 1 {
		t.Fatalf("merges %+v %v", merges, err)
	}
	if _, err := people.UnmergePerson(t.Context(), joined, merges[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if got := merge("j k marrow", "jk marrow"); got != 0 {
		t.Errorf("merged again: %d", got)
	}
	if back := column(t, opened, fmt.Sprintf(`SELECT name FROM person WHERE id = %d`, dotted)); !slices.Equal(back, []string{"J. K. Marrow"}) {
		t.Errorf("the undone person %q", back)
	}
}

// column reads one text column.
func column(t *testing.T, opened *store.Store, query string) []string {
	t.Helper()
	rows, err := opened.Read().QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		out = append(out, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
