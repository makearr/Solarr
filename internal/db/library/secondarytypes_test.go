package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

// A provider's answer replaces what it said before, another provider's types stay, and no answer changes nothing.
func TestSetSecondaryTypes_ReplacesTheSameSourcesTypes(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	works, err := identity.ResolveWorks(t.Context(), opened.Now(), []library.WorkLink{{
		Provider: "musicbrainz:release-group", ExternalID: "nebo", Confidence: 1,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Nebo"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	set := func(source string, types []string) {
		t.Helper()
		if err := identity.SetSecondaryTypes(t.Context(), works[0], source, types); err != nil {
			t.Fatal(err)
		}
	}
	holds := func(want ...string) {
		t.Helper()
		rows, err := opened.Read().QueryContext(t.Context(), "SELECT source || ':' || value FROM work_classification WHERE work_id = ? ORDER BY 1", works[0])
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var got []string
		for rows.Next() {
			var one string
			if err := rows.Scan(&one); err != nil {
				t.Fatal(err)
			}
			got = append(got, one)
		}
		if err := rows.Err(); err != nil || !slices.Equal(got, want) {
			t.Errorf("types = %v, %v; want %v", got, err, want)
		}
	}
	set("musicbrainz", []string{"Live", "Remix"})
	set("deezer", []string{"Compilation"})
	set("musicbrainz", nil)
	holds("deezer:Compilation", "musicbrainz:Live", "musicbrainz:Remix")
	set("musicbrainz", []string{"Remix"})
	holds("deezer:Compilation", "musicbrainz:Remix")
	set("musicbrainz", []string{})
	holds("deezer:Compilation")
}
