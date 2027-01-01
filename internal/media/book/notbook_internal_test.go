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
		"Mara Quell - Ember Roads (with Study Guide)":       "",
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

func TestRead_RefusesWhatOnlySurroundsTheBook(t *testing.T) {
	kindOf := func(title, name string) (string, bool) {
		release, ok := bookSpec{Search{Format: Ebook}}.Read(wanted{title: title, authors: []string{"Mara Quell"}}, indexer.RawItem{Title: name}, judge.Conn{}, time.Time{})
		if !ok || release.Plausible == nil {
			return "", ok
		}
		decision := model.Decision{Outcome: model.OutcomeAccept}
		release.Plausible(&decision)
		return decision.Rejections[0].Got, ok
	}
	for name, want := range map[string]string{
		"Quell Mara Ember IV":                                          "sibling",
		"Mara Quell - Ember III (epub)":                                "sibling",
		"Mara Quell - Ember [Full 6 tomos]":                            "pack",
		"Mara Quell - Ember Colecci\u00f3n Completa":                  "pack",
		"Mara Quell - Ember Collection compl\u00e8te":                 "pack",
		"Mara Quell - Ember L'Int\u00e9grale":                         "pack",
		"Mara Quell - Ember Gesamtausgabe":                             "pack",
		"Mara Quell - Ember alle 4 B\u00e4nde":                        "pack",
		"Mara Quell - Ember collana completa":                          "pack",
		"Mara Quell - Ember complete reeks":                            "pack",
		"Mara Quell - Ember Cole\u00e7\u00e3o Completa":              "pack",
		"Mara Quell - The Ember Chronicles (epub)":                     "pack",
		"Mara Quell - The Ember Encyclopedia":                          "companion",
		"Mara Quell - The Secrets of Ember (epub)":                     "companion",
		"Dreamer of Ember the Biography of Mara Quell":                 "companion",
		"Mara Quell - Los secretos de Ember":                           "companion",
		"Mara Quell - Ember The Graphic Novel, Book 1":                 "adaptation",
		"Mara Quell - Ember (Ember Chronicles 1)":                      "",
		"Mara Quell - Ember Chronicles 1 - Ember":                      "",
		"Mara Quell - Ember Chronicles - Ember (epub)":                 "",
		"Mara Quell - Ember (2 CDs) (mobi)":                            "",
		"Mara Quell - Ember (Biography) (epub)":                        "",
		"Mara Quell - Ember, a graphic novel of the north (epub)":      "",
	} {
		if got, read := kindOf("Ember", name); !read || got != want {
			t.Errorf("%q: refused as %q (read %v), want %q", name, got, read, want)
		}
	}
	// Another spelling of the wanted title may say the words the first does not.
	aliased := wanted{title: "Ember", aliases: []string{"The Secrets of Ember"}, authors: []string{"Mara Quell"}}
	release, _ := bookSpec{Search{Format: Ebook}}.Read(aliased, indexer.RawItem{Title: "Mara Quell - The Secrets of Ember"}, judge.Conn{}, time.Time{})
	if release.Plausible != nil {
		t.Error("a title the book goes by was refused")
	}
	// A title that says such a word itself is wanted with it.
	for _, title := range []string{"The Secrets of Ember", "The Ember Chronicles", "Ember: The Graphic Novel", "The Ember Encyclopedia", "A Biography of Ember", "Ember IV", "The Ember Companion", "Ember Integrale"} {
		if got, read := kindOf(title, "Mara Quell - "+title+" (epub)"); !read || got != "" {
			t.Errorf("%q: refused as %q (read %v)", title, got, read)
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
