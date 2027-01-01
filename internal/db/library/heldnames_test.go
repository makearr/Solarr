package library_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestPhysical_IdentifiedPathsAreThoseOfAWorkAProviderIDNames(t *testing.T) {
	opened, _ := newLibrary(t)
	physical := library.NewPhysical(opened)
	named, local := registerOne(t, physical, "a/named.mkv"), registerOne(t, physical, "b/local.mkv")
	registerOne(t, physical, "c/loose.mkv")
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'One', 'one', 1, 1), (2, 'movie', 'Two', 'two', 1, 1)`,
		`INSERT INTO work_external_id (work_id, provider, external_id, first_seen_at) VALUES (1, 'tmdb', '1', 1), (2, 'local:movie', '2', 1)`,
		fmt.Sprintf(`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, %d, 1), (2, %d, 1)`, named, local),
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	got, err := physical.IdentifiedPaths(t.Context(), 1, []string{"a/named.mkv", "b/local.mkv", "c/loose.mkv", "d/unknown.mkv"})
	if want := (map[string]bool{"a/named.mkv": true}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("identified = %v, %v; want %v", got, err, want)
	}
}
