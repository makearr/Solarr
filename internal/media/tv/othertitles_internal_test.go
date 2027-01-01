package tv

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

type translated struct {
	RichSource
	titles map[int64][]string
}

func (translated) Configured() bool { return true }

func (s translated) SeriesTitles(_ context.Context, id int64) ([]string, error) {
	return s.titles[id], nil
}

func TestRefit_ATitleInAnotherLanguageKeepsTheRules(t *testing.T) {
	german := []string{"Der stille Hafen"}
	resolver := Resolver{Service: Service{TMDB: translated{titles: map[int64][]string{1: german, 2: german}}}}
	guess := FolderGuess{Title: "Der stille Hafen"}
	for name, test := range map[string]struct {
		candidates []Candidate
		silent     bool
		unsure     bool
	}{
		"one series of the title":        {candidates: []Candidate{{TVDBID: 11, TMDBID: 1, Title: "The Quiet Harbour", Year: 2019}}},
		"a listed title with a country":  {candidates: []Candidate{{TVDBID: 11, TMDBID: 1, Title: "The Quiet Harbour (US)"}}, unsure: true},
		"another hit of the listed name": {candidates: []Candidate{{TVDBID: 11, TMDBID: 1, Title: "The Quiet Harbour"}, {TVDBID: 13, TMDBID: 3, Title: "The Quiet Harbour (2004)"}}, unsure: true},
		"a silent source":                {candidates: []Candidate{{TVDBID: 11, TMDBID: 1, Title: "The Quiet Harbour"}}, silent: true, unsure: true},
	} {
		offered := fitted(test.candidates, guess, test.silent)
		resolver.refit(t.Context(), test.candidates, guess, offered)
		fit := offered[0].Fit
		if fit.Score < model.ClearLeadFloor || fit.Unsure != test.unsure {
			t.Errorf("%s: fit %.2f unsure %t, want a lead's score and unsure %t", name, fit.Score, fit.Unsure, test.unsure)
		}
	}
}
