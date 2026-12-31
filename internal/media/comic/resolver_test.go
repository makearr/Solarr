package comic

import (
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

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

// Candidates are ranked by how well they fit, not by the order the providers answered.
func TestIdentifications_RankByFitNotByResultOrder(t *testing.T) {
	found := []Candidate{
		{Provider: "gcd", ID: "fr", Title: "Étoile Nord et les autres", Year: 1961, Language: "fr", Count: 24},
		{Provider: "gcd", ID: "short", Title: "Etoile Nord (1969)", Year: 1969, Language: "en", Count: 6},
		{Provider: "gcd", ID: "full", Title: "Etoile Nord (1966)", Year: 1966, Language: "en", Count: 41},
	}
	got := identifications(found, Evidence{Series: "Etoile Nord", Year: 1961, Files: 40}, []string{"en"})
	var ids []string
	for _, one := range got {
		ids = append(ids, one.ExternalID.ExternalID)
	}
	if !reflect.DeepEqual(ids, []string{"full", "short", "fr"}) {
		t.Errorf("ranked %v, want the English series whose issue count fits the 40 files first", ids)
	}
	if got[0].Confidence <= got[1].Confidence || got[1].Confidence <= got[2].Confidence || got[0].Confidence >= 0.9 {
		t.Errorf("confidences %.2f %.2f %.2f, want falling and below the commit threshold", got[0].Confidence, got[1].Confidence, got[2].Confidence)
	}
}

func TestIdentifications_ASeriesThatBeganYearsAwayNeverOutranksTheOneOfTheFilesYear(t *testing.T) {
	found := []Candidate{
		{ID: "later", Title: "Etoile Nord (1968)", Year: 1968, Language: "en", Count: 50},
		{ID: "first", Title: "Étoile Nord (1961)", Year: 1961, Language: "fr", Count: 50},
	}
	got := identifications(found, Evidence{Series: "Etoile Nord", Year: 1961, Files: 40}, []string{"en"})
	if len(got) != 2 || got[0].ExternalID.ExternalID != "first" {
		t.Errorf("ranked %+v, want the series of the files' year first", got)
	}
}

// A folder year that came from another edition's series is a hint: when it yields only an other-language edition, the one
// series in the wanted language at another year is picked, and committed once the files' count fits it.
func TestPick_AYearThatYieldsOnlyAnotherEditionWidensToTheWantedLanguage(t *testing.T) {
	found := []Candidate{
		{ID: "fr", Title: "Etoile Nord", Year: 1961, Language: "fr", Count: 50},
		{ID: "en", Title: "Etoile Nord", Year: 1968, Language: "en", Count: 50},
	}
	got, confidence, ok := pick(found, Evidence{Series: "Etoile Nord", Year: 1961, Files: 40}, []string{"en"})
	if !ok || got.ID != "en" || !model.AcceptsFolderMatch(confidence, nil) {
		t.Errorf("picked %+v at %.2f (ok %v), want the English series committed", got, confidence, ok)
	}
	if _, confidence, _ := pick(found, Evidence{Series: "Etoile Nord", Year: 1961, Files: 2}, []string{"en"}); model.AcceptsFolderMatch(confidence, nil) {
		t.Errorf("files that do not fit the series' count committed at %.2f", confidence)
	}
	alone := found[:1]
	if _, confidence, _ := pick(alone, Evidence{Series: "Etoile Nord", Year: 1961, Files: 40}, []string{"en"}); model.AcceptsFolderMatch(confidence, nil) {
		t.Errorf("the other edition alone committed at %.2f", confidence)
	}
}

// Without a count that fits, two of the lesser signals (the files' language, issue numbers inside the run, the publisher) commit the widened pick; one does not.
func TestPick_AWidenedPickNeedsTheFilesOwnEvidence(t *testing.T) {
	found := []Candidate{
		{ID: "fr", Title: "Etoile Nord", Year: 1961, Language: "fr", Count: 30, Publisher: "Maison"},
		{ID: "en", Title: "Etoile Nord", Year: 1968, Language: "en", Count: 30, Publisher: "House"},
	}
	for name, tc := range map[string]struct {
		ev     Evidence
		commit bool
	}{
		"language and numbers":   {Evidence{Series: "Etoile Nord", Year: 1961, Files: 2, Language: "en", Numbers: []int{1, 2}}, true},
		"numbers and publisher":  {Evidence{Series: "Etoile Nord", Year: 1961, Files: 2, Publisher: "House", Numbers: []int{1, 2}}, true},
		"language alone":         {Evidence{Series: "Etoile Nord", Year: 1961, Files: 2, Language: "en"}, false},
		"numbers past the run":   {Evidence{Series: "Etoile Nord", Year: 1961, Files: 2, Language: "en", Numbers: []int{1, 99}}, false},
		"a publisher that clash": {Evidence{Series: "Etoile Nord", Year: 1961, Files: 2, Publisher: "Other", Numbers: []int{1}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, confidence, ok := pick(found, tc.ev, []string{"en"})
			if !ok || got.ID != "en" || model.AcceptsFolderMatch(confidence, nil) != tc.commit {
				t.Errorf("picked %s at %.2f (ok %v), commit want %v", got.ID, confidence, ok, tc.commit)
			}
		})
	}
}

// The one series of a title is picked when the folder's year fits none of its runs, once the files' own evidence corroborates it.
func TestPick_TheOnlyRunOfATitleIsPickedWhenTheFolderYearFitsNone(t *testing.T) {
	found := []Candidate{{ID: "only", Title: "Etoile Nord", Year: 1969, Language: "en", Count: 45}}
	got, confidence, ok := pick(found, Evidence{Series: "Etoile Nord", Year: 1961, Files: 40}, []string{"en"})
	if !ok || got.ID != "only" || !model.AcceptsFolderMatch(confidence, nil) {
		t.Errorf("picked %+v at %.2f (ok %v), want the only run committed", got, confidence, ok)
	}
	if _, confidence, _ := pick(found, Evidence{Series: "Etoile Nord", Year: 1961, Files: 2}, []string{"en"}); model.AcceptsFolderMatch(confidence, nil) {
		t.Errorf("files that do not corroborate committed at %.2f", confidence)
	}
	two := append(slices.Clone(found), Candidate{ID: "other", Title: "Etoile Nord", Year: 1990, Language: "en", Count: 45})
	if _, _, ok := pick(two, Evidence{Series: "Etoile Nord", Year: 1961, Files: 40}, []string{"en"}); ok {
		t.Error("two runs, neither at the year, were guessed between")
	}
}

func TestScoreOf_AnAccentedTitleScoresAsItsPlainSpellingAndTheExactYearOutranksANeighbour(t *testing.T) {
	ev := Evidence{Series: "Etoile Nord", Year: 1961}
	plain := scoreOf(Candidate{Title: "Etoile Nord (1961)", Year: 1961}, ev, nil)
	accented := scoreOf(Candidate{Title: "Étoile Nord (1961)", Year: 1961}, ev, nil)
	neighbour := scoreOf(Candidate{Title: "Étoile Nord (1962)", Year: 1962}, ev, nil)
	if plain != accented || accented <= neighbour {
		t.Errorf("plain %v accented %v neighbour %v, want the two spellings equal and a neighbour year lower", plain, accented, neighbour)
	}
}

// A candidate of the exact title and the folder's own year is marked so a held unit offers one-click Confirm, even when its
// language puts the confidence under the floor.
func TestIdentifications_ExactTitleAndYearIsMarkedForConfirm(t *testing.T) {
	found := []Candidate{
		{Provider: "gcd", ID: "fr", Title: "Etoile Nord", Year: 1961, Language: "fr", Count: 50},
		{Provider: "gcd", ID: "near", Title: "Etoile Nord", Year: 1962, Language: "en", Count: 50},
	}
	got := identifications(found, Evidence{Series: "Etoile Nord", Year: 1961, Files: 40}, []string{"en"})
	marked := map[string]bool{}
	for _, one := range got {
		for _, fact := range one.Evidence {
			if fact.Kind == model.EvidenceExactTitleYear {
				marked[one.ExternalID.ExternalID] = true
			}
		}
	}
	if !reflect.DeepEqual(marked, map[string]bool{"fr": true}) {
		t.Errorf("marked %v, want only the candidate of the exact year", marked)
	}
}

func TestEvidenceOfPath_AVolumeFolderYearAndTheSeriesFolderNameMarkTheAccentedEditionForConfirm(t *testing.T) {
	for _, rel := range []string{"Asterisk/Volume 01 (1961)/Asterisk 001.cbz", "Asterisk/Volume 01 (1961)/001.cbz", "Volume 01 (1961)/001.cbz"} {
		ev := evidenceOfPath(rel, Facts{})
		if rel == "Volume 01 (1961)/001.cbz" {
			ev.Series = "Asterisk"
		}
		found := []Candidate{{Provider: "gcd", ID: "1", Title: "Astérisk (1961)", Year: 1961, Language: "en"}}
		got := identifications(found, ev, []string{"en"})
		if len(got) != 1 || !slices.ContainsFunc(got[0].Evidence, func(e model.MatchEvidence) bool { return e.Kind == model.EvidenceExactTitleYear }) {
			t.Errorf("%s: evidence %+v (series %q year %d), want exact_title_year", rel, got, ev.Series, ev.Year)
		}
	}
}

func TestNamesASeries_ABareNumberOrAVolumeFolderIsNoTitle(t *testing.T) {
	for series, want := range map[string]bool{"Asterisk": true, "Astérisk 2": true, "001": false, "Volume 01": false, "Volume 01 (1961)": false, "": false, ".": false} {
		if got := namesASeries(series); got != want {
			t.Errorf("namesASeries(%q) = %v, want %v", series, got, want)
		}
	}
}

func TestEvidenceOfPath_ARealShapeFileNamedWithSeriesYearVolumeAndIssue(t *testing.T) {
	for _, rel := range []string{"Asterisk (1961) Volume 01 Issue 001.cbz", "Volume 01 (1961)/Asterisk (1961) Volume 01 Issue 001.cbz"} {
		ev := evidenceOfPath(rel, Facts{})
		t.Logf("%s: series %q year %d", rel, ev.Series, ev.Year)
	}
	ev := evidenceOfPath("Asterisk/Volume 01 (1961)/Asterisk (1961) Volume 01 Issue 001.cbz", Facts{})
	found := []Candidate{{Provider: "gcd", ID: "1", Title: "Astérisk (1961)", Year: 1961, Language: "en", Count: 40}}
	ev.Files = 40
	got := identifications(found, ev, []string{"en"})
	if !slices.ContainsFunc(got[0].Evidence, func(e model.MatchEvidence) bool { return e.Kind == model.EvidenceExactTitleYear }) {
		t.Errorf("series %q year %d: evidence %+v, want exact_title_year", ev.Series, ev.Year, got[0].Evidence)
	}
}

func TestEvidenceOfPath_TheVolumeFolderYearOutranksAnIssuesCoverYear(t *testing.T) {
	ev := evidenceOfPath("Vorpal Brundle/Volume 01 (1963)/Vorpal Brundle 283 (1986) (Digital).cbz", Facts{})
	if ev.Year != 1963 {
		t.Errorf("year %d, want the series' 1963", ev.Year)
	}
	if ev := evidenceOfPath("Vorpal Brundle 283 (1986) (Digital).cbz", Facts{}); ev.Year != 1986 {
		t.Errorf("year %d, want the only one named", ev.Year)
	}
}
