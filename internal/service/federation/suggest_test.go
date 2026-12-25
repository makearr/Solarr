package federation_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

func TestResembles(t *testing.T) {
	mine := []federation.Candidate{
		{ID: 1, Name: "Films", MediaType: "movie", Folders: []string{"/media/films"}},
		{ID: 2, Name: "Children", MediaType: "movie", Folders: []string{"/media/kids"}},
		{ID: 3, Name: "Kids", MediaType: "tv", Folders: []string{"/media/kids"}},
		{ID: 4, Name: "Other", MediaType: "movie", Folders: []string{"/media/kids-old"}},
	}
	theirs := federation.Candidate{ID: 9, Name: "films ", MediaType: "movie", Folders: []string{"/media/kids"}}
	got := federation.Resembles(mine, theirs, map[int64]float64{1: 0.49, 2: 0.5, 3: 1})
	want := []instancelink.Suggestion{{CategoryID: 1, Reasons: []string{"name"}}, {CategoryID: 2, Reasons: []string{"folder", "overlap"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
