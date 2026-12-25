package library_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestPeersSampleWorksAndHolding(t *testing.T) {
	opened, _ := newLibrary(t)
	for id := 1; id <= 4; id++ {
		execute(t, opened, fmt.Sprintf(`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (%d, 'movie', 'Example %d', 'example', 1, 1)`, id, id))
		execute(t, opened, fmt.Sprintf(`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '%d0', %d, 1)`, id, id))
		category := 7
		if id == 4 {
			category = 8
		}
		execute(t, opened, fmt.Sprintf(`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (%d, %d, 1, 'MISSING')`, id, category))
	}
	peers := library.NewPeers(opened)

	count, err := peers.WorkCount(t.Context(), 7)
	if err != nil || count != 3 {
		t.Fatalf("count %d, %v", count, err)
	}
	sample, err := peers.SampleWorks(t.Context(), 7, 2)
	if want := []map[string]string{{"tmdb": "10"}, {"tmdb": "20"}}; err != nil || !reflect.DeepEqual(sample, want) {
		t.Fatalf("sample %v, %v", sample, err)
	}
	holding, err := peers.LibrariesHolding(t.Context(), []map[string]string{{"tmdb": "20"}, {"tmdb": "40"}, {"tmdb": "99"}})
	if want := [][]int64{{7}, {8}, nil}; err != nil || !reflect.DeepEqual(holding, want) {
		t.Fatalf("holding %v, %v", holding, err)
	}
}
