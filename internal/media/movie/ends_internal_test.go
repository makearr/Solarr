package movie

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsemovie"
)

func TestEndsOnly(t *testing.T) {
	for title, want := range map[string]bool{
		"Quill.Solitude.No Harbour.":     true,
		"No Harbour: The Long Way Round": false,
		"No Harbour":                     false,
		"Harbour":                        false,
	} {
		if got := endsOnly(Candidate{Title: title}, parsemovie.Info{Title: "No Harbour"}); got != want {
			t.Errorf("endsOnly(%q) = %t", title, got)
		}
	}
	listed := Candidate{Title: "Quill's No Harbour", Listed: []string{"No Harbour"}}
	if endsOnly(listed, parsemovie.Info{Title: "No Harbour"}) {
		t.Error("a listed title is the title")
	}
}
