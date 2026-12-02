package comic

import "testing"

func TestSameTitleIgnoresAccentsAndCase(t *testing.T) {
	if !sameTitle("Étoile Nord", "ETOILE NORD") || sameTitle("Étoile Nord", "Étoile Sud") {
		t.Error("accents and case must not tell titles apart, and different titles must stay apart")
	}
}

func TestPick_ChoosesTheEditionTheFileSaysThenTheLibrarysPreferredLanguage(t *testing.T) {
	found := []Candidate{
		{ID: "fr", Title: "Étoile Nord", Year: 1961, Language: "fr"},
		{ID: "en", Title: "Etoile Nord", Year: 1961, Language: "en"},
	}
	for name, test := range map[string]struct {
		file      string
		preferred []string
		want      string
		sure      bool
	}{
		"the file says french":    {"fr", []string{"en"}, "fr", true},
		"the file says nothing":   {"", []string{"en"}, "en", true},
		"neither is held":         {"", []string{"de"}, "en", false},
		"the file outranks taste": {"en", []string{"fr"}, "en", true},
	} {
		best, confidence, ok := pick(found, Evidence{Series: "Etoile Nord", Year: 1961, Language: test.file}, test.preferred)
		if !ok || best.ID != test.want || (confidence >= 0.9) != test.sure {
			t.Errorf("%s: picked %q at %.2f, want %q (sure %v)", name, best.ID, confidence, test.want, test.sure)
		}
	}
}

// An English edition on disk with no tags must not become the French original just because the folded titles agree.
func TestPick_ALoneEditionInAnUnwantedLanguageIsLeftForReview(t *testing.T) {
	french := []Candidate{{ID: "fr", Title: "Étoile Nord", Year: 1961, Language: "fr"}}
	both := append([]Candidate{{ID: "en", Title: "Etoile Nord", Year: 1961, Language: "en"}}, french...)
	for name, test := range map[string]struct {
		found     []Candidate
		file      string
		preferred []string
		want      string
		sure      bool
	}{
		"only the original, english wanted":    {french, "", []string{"en"}, "fr", false},
		"only the original, nothing preferred": {french, "", nil, "fr", true},
		"only the original, file says french":  {french, "fr", []string{"en"}, "fr", true},
		"only the original, file says english": {french, "en", nil, "fr", false},
		"both, english wanted":                 {both, "", []string{"en"}, "en", true},
		"both, the plain spelling as written":  {both, "", nil, "en", true},
	} {
		best, confidence, ok := pick(test.found, Evidence{Series: "Etoile Nord", Year: 1961, Language: test.file}, test.preferred)
		if !ok || best.ID != test.want || (confidence >= 0.9) != test.sure {
			t.Errorf("%s: picked %q at %.2f, want %q (sure %v)", name, best.ID, confidence, test.want, test.sure)
		}
	}
}
