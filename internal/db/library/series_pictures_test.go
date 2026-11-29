package library_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Every picture of a work is listed, the poster first, and the photos of the fifteen people billed first and no more.
func TestPictureAddressesOf_ListsEveryImageAndTheFirstFifteenPeople(t *testing.T) {
	opened, _ := newLibrary(t)
	var credits []library.SeriesCreditWrite
	for order := 0; order < 17; order++ {
		credits = append(credits, library.SeriesCreditWrite{
			Provider: "tmdb", ExternalID: fmt.Sprint(order), Name: fmt.Sprintf("Person %d", order), Role: "cast", Ord: order,
			ImageURL: fmt.Sprintf("https://img.example/p%d.jpg", order),
		})
	}
	write := library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: "Show", SortTitle: "show"},
		IDs:  []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "1"}},
		Fields: []library.SeriesFieldWrite{{Field: "images", Provider: "tvmaze",
			Value: `[{"Kind":"poster","URL":"https://img.example/poster.jpg"},{"Kind":"backdrop","URL":"https://img.example/back.jpg"}]`}},
		Credits: credits,
	}
	if _, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), write); err != nil {
		t.Fatal(err)
	}

	set, err := library.NewSeriesReader(opened).PictureAddressesOf(t.Context(), "tv", "network", 100)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(set.Posters, []string{"https://img.example/poster.jpg"}) || !reflect.DeepEqual(set.Backdrops, []string{"https://img.example/back.jpg"}) {
		t.Errorf("posters %v backdrops %v, want the poster and the backdrop", set.Posters, set.Backdrops)
	}
	if len(set.Photos) != library.PeoplePerWork {
		t.Errorf("%d photos, want %d", len(set.Photos), library.PeoplePerWork)
	}
}

func TestPictureAddressesOf_IncludesTheCoverOfEachShowOfTheType(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, entry := range []struct{ mediaType, name, poster string }{
		{"audiobook", "Show A", "https://cdn.show.example/a.jpg"}, {"audiobook", "Show B", ""}, {"music", "Mix", "https://cdn.show.example/m.jpg"},
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO collection (media_type, name, kind, source, added_at, poster_url) VALUES (?, ?, 'franchise', 'test', 0, ?)`, entry.mediaType, entry.name, entry.poster); err != nil {
			t.Fatal(err)
		}
	}
	set, err := library.NewSeriesReader(opened).PictureAddressesOf(t.Context(), "audiobook", "network", 100)
	if err != nil || !reflect.DeepEqual(set.Posters, []string{"https://cdn.show.example/a.jpg"}) {
		t.Errorf("posters = %v, %v; want the one show cover of the type", set.Posters, err)
	}
}
