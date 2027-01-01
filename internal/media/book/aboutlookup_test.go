package book

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/googlebooks"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
)

type summariesFirst struct{ fakeOpenLibrary }

func (*summariesFirst) Search(context.Context, string, string, int) ([]openlibrary.Doc, error) {
	return []openlibrary.Doc{{Key: "/works/OL1W", Title: "Summary of The Lantern Keeper", AuthorNames: []string{"Quick Notes"}}}, nil
}

type theBookSecond struct{ fakeGoogle }

func (theBookSecond) Search(context.Context, string, string, int) ([]googlebooks.Volume, error) {
	var out []googlebooks.Volume
	for i, title := range []string{"The Lantern Keeper: Study Guide", "The Lantern Keeper"} {
		volume := googlebooks.Volume{ID: "g" + strconv.Itoa(i)}
		volume.VolumeInfo.Title, volume.VolumeInfo.Authors = title, []string{"Mara Quell"}
		out = append(out, volume)
	}
	return out, nil
}

func TestLookupPutsBooksAboutTheBookLast(t *testing.T) {
	service := Service{Format: Ebook, OpenLibrary: &summariesFirst{}, GoogleBooks: theBookSecond{},
		PriorityFor: func(int64) []string { return []string{"openlibrary", "googlebooks"} }}
	found, err := catalogSource{service}.Lookup(context.Background(), media.AddLookup{Query: "The Lantern Keeper", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, candidate := range found {
		titles = append(titles, candidate.Title)
	}
	want := []string{"The Lantern Keeper", "Summary of The Lantern Keeper", "The Lantern Keeper: Study Guide"}
	if !slices.Equal(titles, want) {
		t.Errorf("titles %q, want %q", titles, want)
	}
}
