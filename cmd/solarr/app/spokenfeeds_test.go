package app

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestSpokenWordLibrary_TheKindsMadeForItTakeItElseTheFirstLibrary(t *testing.T) {
	general := settings.Category{ID: 1, MediaType: "audiobook"}
	drama := settings.Category{ID: 2, MediaType: "audiobook", Kind: "audio_drama"}
	kids := settings.Category{ID: 3, MediaType: "audiobook", Kind: "kids"}
	second := settings.Category{ID: 4, MediaType: "audiobook"}
	cases := []struct {
		name       string
		categories []settings.Category
		id         int64
		want       bool
	}{
		{"the audio drama library", []settings.Category{general, drama, kids}, 2, true},
		{"the children's library", []settings.Category{general, drama, kids}, 3, true},
		{"the general one when others exist", []settings.Category{general, drama}, 1, false},
		{"the first one when none is made for it", []settings.Category{general, second}, 1, true},
		{"not the second one", []settings.Category{general, second}, 4, false},
	}
	for _, c := range cases {
		if got := spokenWordLibrary(c.categories, "audiobook", c.id); got != c.want {
			t.Errorf("%s: = %v, want %v", c.name, got, c.want)
		}
	}
}
