package book

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/media"
)

type saysLied struct{}

func (saysLied) StandingFor(_ context.Context, _ string, _ int64, _, name string) []library.Standing {
	if name != "Das Lied" {
		return nil
	}
	return []library.Standing{{Name: "Song of the Beast"}}
}

func TestAListedBookWinsOverALiteralTitleNobodyWants(t *testing.T) {
	r := Resolver{Service: Service{Format: Audiobook}, Lists: saysLied{}, Languages: func(int64) []string { return []string{"en"} }}
	found := []Candidate{
		{Title: "Song of the Beast", Author: "Mara Quell", Traits: media.Traits{OriginalLanguage: "en"}},
		{Title: "Das Lied", Author: "Mara Quell", Traits: media.Traits{OriginalLanguage: "fr"}},
	}
	titles := func(info parsebook.Info) []string {
		var out []string
		for _, candidate := range r.listed(t.Context(), 1, info, slices.Clone(found)) {
			out = append(out, candidate.Title)
		}
		return out
	}
	if got := titles(parsebook.Info{Title: "Das Lied", Author: "Mara Quell"}); !slices.Equal(got, []string{"Song of the Beast"}) {
		t.Errorf("unwanted literal title: %v", got)
	}
	if got := titles(parsebook.Info{Title: "Das Lied", Author: "Mara Quell", Language: "fr"}); !slices.Equal(got, []string{"Song of the Beast", "Das Lied"}) {
		t.Errorf("the file's own language: %v", got)
	}
}
