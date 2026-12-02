package book

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func TestAudiobookLevelsOfferNarratorsOnTheirRoleAndABookDoesNot(t *testing.T) {
	var audiobook []string
	for _, level := range Audiobook.Levels() {
		audiobook = append(audiobook, level.Key+":"+level.Role)
	}
	want := []string{"shows:", "books:", "authors:", "narrators:narrator", "series:", "publishers:"}
	if len(audiobook) != len(want) {
		t.Fatalf("audiobook levels = %v, want %v", audiobook, want)
	}
	for index := range want {
		if audiobook[index] != want[index] {
			t.Fatalf("audiobook levels = %v, want %v", audiobook, want)
		}
	}
	for _, level := range Ebook.Levels() {
		if level.Key == LevelNarrators {
			t.Errorf("an ebook library has a Narrators level")
		}
	}
}

func TestShowsAreTheFirstLevelOfAPodcastLibraryAndBooksTheFirstOfAnAudiobookOne(t *testing.T) {
	keys := func(kind string) []string {
		var out []string
		for _, level := range model.LevelsOfKind(Audiobook.Levels(), kind) {
			out = append(out, level.Key)
		}
		return out
	}
	if got, want := keys("podcasts"), []string{"shows", "authors", "narrators", "series", "publishers"}; !reflect.DeepEqual(got, want) {
		t.Errorf("podcast levels = %v, want %v", got, want)
	}
	if got, want := keys("general"), []string{"books", "authors", "narrators", "series", "publishers"}; !reflect.DeepEqual(got, want) {
		t.Errorf("audiobook levels = %v, want %v", got, want)
	}
}
