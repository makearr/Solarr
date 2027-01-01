package book

import (
	"strings"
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

func TestRead_RefusesAnAudiobookTooSmallForItsLength(t *testing.T) {
	w := wanted{title: "Ember Roads", authors: []string{"Mara Quell"}, runtimeMs: 10 * 3600 * 1000}
	for size, want := range map[int64]bool{20 << 20: true, 150 << 20: false, 0: false} {
		release, ok := bookSpec{Search{Format: Audiobook}}.Read(w, indexer.RawItem{Title: "Mara Quell - Ember Roads (m4b)", SizeBytes: size}, judge.Conn{}, time.Time{})
		if !ok {
			t.Fatalf("size %d: not read", size)
		}
		decision := model.Decision{Outcome: model.OutcomeAccept}
		if release.Plausible != nil {
			release.Plausible(&decision)
		}
		if got := decision.Outcome == model.OutcomeReject; got != want {
			t.Errorf("size %d: refused %v, want %v", size, got, want)
		}
	}
}

func TestRead_MarksAnAbridgedReadingAndCarriesTheLanguage(t *testing.T) {
	w := wanted{title: "Ember Roads", authors: []string{"Mara Quell"}}
	read := func(name string) (float64, []string) {
		release, ok := bookSpec{Search{Format: Audiobook}}.Read(w, indexer.RawItem{Title: name}, judge.Conn{}, time.Time{})
		if !ok {
			t.Fatalf("%q not read", name)
		}
		decision := model.Decision{Outcome: model.OutcomeAccept}
		if release.Plausible != nil {
			release.Plausible(&decision)
		}
		return decision.Score(), release.Facts.File.AudioLanguages
	}
	if score, _ := read("Mara Quell - Ember Roads (Abridged) (m4b)"); score >= 0 {
		t.Errorf("abridged scores %v", score)
	}
	if score, _ := read("Mara Quell - Ember Roads (Unabridged) (m4b)"); score != 0 {
		t.Errorf("unabridged scores %v", score)
	}
	for name, want := range map[string]string{
		"Mara_Quell-Ember_Roads-AUDIOBOOK-WEB-DE-2020-GRP": "de",
		"Mara.Quell-Ember.Roads-FR-AUDIOBOOK-2020-GRP":     "fr",
		"Mara Quell - Ember Roads (German) (m4b)":          "de",
		"Mara Quell - Ember Roads (m4b)":                   "",
	} {
		_, languages := read(name)
		if got := strings.Join(languages, ","); got != want {
			t.Errorf("%q: languages %q, want %q", name, got, want)
		}
	}
}
