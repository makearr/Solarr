package tv

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

func TestAListWithoutSharedIdsIsMatchedByDateAndTitle(t *testing.T) {
	own := []otherPlace{
		{Title: "Harbor Lights", Date: "2025-03-01"}, // date and title
		{Title: "Salt Road", Date: "2025-03-08"},     // title alone, its date differs
		{Title: "Untitled", Date: "2025-03-15"},      // date alone
		{Title: "Paper Gulls", Date: "2025-03-22"},   // not listed
		{Title: "Twins", Date: "2025-04-01"},         // two places claim it
		{Title: "Two Of A Kind", Date: "2025-04-08"}, // shares its title with another
		{Title: "Two Of A Kind", Date: "2025-04-15"},
	}
	at := func(number int, title, date string) otherPlace {
		return otherPlace{Place: Key{1, number}, Title: title, Date: date}
	}
	listed := []otherPlace{
		at(3, "Harbor Lights", "2025-03-01"), at(1, "Salt Road", "2024-01-01"), at(2, "The Long Tide", "2025-03-15"),
		at(5, "Twins", "2025-04-01"), at(6, "Twins", "2025-04-01"), at(7, "Two of a Kind", ""),
	}
	placeOf, weak := matchListed(own, listed)
	if want := (map[int]Key{0: {1, 3}, 1: {1, 1}, 2: {1, 2}}); !reflect.DeepEqual(placeOf, want) {
		t.Errorf("places = %v, want %v", placeOf, want)
	}
	if want := (map[int]bool{0: false, 1: true, 2: true}); !reflect.DeepEqual(weak, want) {
		t.Errorf("weak = %v, want %v", weak, want)
	}
	placeOf, _ = matchListed([]otherPlace{{Title: "A", Date: "2025-01-01"}, {Title: "B", Date: "2025-01-02"}},
		[]otherPlace{at(1, "A", "2025-01-01"), at(1, "B", "2025-01-02")})
	if len(placeOf) != 0 {
		t.Errorf("two episodes on one place: %v, want neither", placeOf)
	}
}

func TestEpisodeGroupsNumberSeasonsFromOneUnlessTheFirstIsSpecials(t *testing.T) {
	group := func(orders []int, season int) tmdb.EpisodeGroup {
		var out tmdb.EpisodeGroup
		for _, order := range orders {
			out.Groups = append(out.Groups, struct {
				Name     string              `json:"name"`
				Order    int                 `json:"order"`
				Episodes []tmdb.GroupEpisode `json:"episodes"`
			}{Order: order, Episodes: []tmdb.GroupEpisode{{Order: 0, SeasonNumber: season}}})
		}
		return out
	}
	places := func(listed []otherPlace) (out []Key) {
		for _, episode := range listed {
			out = append(out, episode.Place)
		}
		return out
	}
	for name, check := range map[string]struct {
		group tmdb.EpisodeGroup
		want  []Key
	}{
		"from zero":      {group([]int{0, 1}, 1), []Key{{1, 1}, {2, 1}}},
		"specials first": {group([]int{0, 1}, 0), []Key{{0, 1}, {1, 1}}},
		"from one":       {group([]int{1, 2}, 1), []Key{{1, 1}, {2, 1}}},
	} {
		if got := places(fromEpisodeGroup(check.group)); !reflect.DeepEqual(got, check.want) {
			t.Errorf("%s: places = %v, want %v", name, got, check.want)
		}
	}
}
