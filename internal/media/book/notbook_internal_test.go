package book

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/identify/model"
)

func TestRead_RefusesWhatIsNotTheBookAlone(t *testing.T) {
	w := wanted{title: "Ember Roads", authors: []string{"Mara Quell"}}
	for name, want := range map[string]string{
		"Mara Quell - Ember Roads (epub)":                   "",
		"Mara Quell - Ember Roads (with Study Guide)":        "",
		"Mara Quell - Ember Roads Omnibus (epub)":           "pack",
		"Summary of Ember Roads by Mara Quell (epub)":       "summary",
		"Study Guide for Ember Roads by Mara Quell (epub)":  "summary",
		"Mara Quell - Ember Roads Part 3 of 5 (epub)":       "fragment",
		"Mara Quell - Ember Roads 2019 1080p BluRay x264-G": "video",
	} {
		release, ok := bookSpec{Search{Format: Ebook}}.Read(w, indexer.RawItem{Title: name}, judge.Conn{}, time.Time{})
		if !ok {
			t.Errorf("%q: not read as the book", name)
			continue
		}
		decision := model.Decision{Outcome: model.OutcomeAccept}
		if release.Plausible != nil {
			release.Plausible(&decision)
		}
		got := ""
		if len(decision.Rejections) == 1 && decision.Outcome == model.OutcomeReject && decision.Rejections[0].Rule == model.RuleNotTheBook {
			got = decision.Rejections[0].Got
		}
		if got != want {
			t.Errorf("%q: refused as %q, want %q (%+v)", name, got, want, decision)
		}
	}
}
