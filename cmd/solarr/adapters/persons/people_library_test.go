package persons_test

import (
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/persons"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
)

func TestAPersonsKnownForGoesToTheLibraryOfItsKind(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	series, err := cache.CreateCategory(t.Context(), "tv", "Series", 0)
	if err != nil {
		t.Fatal(err)
	}
	films, err := cache.CreateCategory(t.Context(), "movie", "Movies", 0)
	if err != nil {
		t.Fatal(err)
	}
	people := persons.People{Categories: settingsview.Categories{Cache: cache}}
	for _, one := range []struct {
		kind string
		page int64
		want int64
	}{{"movie", series.ID, films.ID}, {"tv", series.ID, series.ID}, {"tv", films.ID, series.ID}, {"album", series.ID, 0}} {
		if got := people.LibraryFor(one.kind, one.page, []int64{series.ID, films.ID}); got != one.want {
			t.Errorf("LibraryFor(%q, page %d) = %d, want %d", one.kind, one.page, got, one.want)
		}
	}
	if got := (persons.People{}).LibraryFor("movie", 1, []int64{1}); got != 0 {
		t.Errorf("an adapter with no categories answers %d, want none and no panic", got)
	}
}

func TestAnAlbumOnAPersonsPageGoesToTheMusicLibrary(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	series, err := cache.CreateCategory(t.Context(), "tv", "Series", 0)
	if err != nil {
		t.Fatal(err)
	}
	songs, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	people := persons.People{Categories: settingsview.Categories{Cache: cache}}
	if got := people.LibraryFor("music", series.ID, []int64{series.ID, songs.ID}); got != songs.ID {
		t.Errorf("LibraryFor(music, series page) = %d, want the music library %d", got, songs.ID)
	}
}

func TestAKnownForTargetNeverPointsAtALibraryTheCallerCannotRead(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	series, err := cache.CreateCategory(t.Context(), "tv", "Series", 0)
	if err != nil {
		t.Fatal(err)
	}
	films, err := cache.CreateCategory(t.Context(), "movie", "Movies", 0)
	if err != nil {
		t.Fatal(err)
	}
	people := persons.People{Categories: settingsview.Categories{Cache: cache}}
	if got := people.LibraryFor("movie", series.ID, []int64{series.ID}); got != 0 {
		t.Errorf("a caller without the movie library got target %d (movies %d), want none", got, films.ID)
	}
}
