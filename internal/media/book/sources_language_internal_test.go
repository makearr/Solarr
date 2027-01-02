package book

import (
	"testing"

	"github.com/makearr/Solarr/internal/metadata/wikidata"
)

// Wikidata's languages are in no order, so several of them never lead over a provider that names one.
func TestWikidatasSeveralLanguagesOnlyFill(t *testing.T) {
	provider := Book{Title: "The Lantern Keeper", Language: "en"}
	if got := Merge(FromWikidata(wikidata.WorkFacts{Languages: []string{"de", "en"}}), provider).Language; got != "en" {
		t.Errorf("language = %q; want the provider's over several of Wikidata's", got)
	}
	if got := Merge(FromWikidata(wikidata.WorkFacts{Languages: []string{"de"}}), provider).Language; got != "de" {
		t.Errorf("language = %q; want Wikidata's when it names exactly one", got)
	}
	if got := Merge(Book{Title: "The Lantern Keeper"}, FromWikidata(wikidata.WorkFacts{Languages: []string{"de", "en"}})).spareLanguage; got != "de" {
		t.Errorf("fallback = %q; want one of Wikidata's kept for a book no provider names the language of", got)
	}
}
