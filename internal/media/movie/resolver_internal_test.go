package movie

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
)

func TestPickCandidateTakesALoneTitleWithoutAYearAndABoundedTitleInTheExactYear(t *testing.T) {
	hits := func(titles ...string) []Candidate {
		var out []Candidate
		for i, title := range titles {
			out = append(out, Candidate{TMDBID: int64(i + 1), Title: title, Year: 2012})
		}
		return out
	}
	cases := []struct {
		name       string
		info       parsemovie.Info
		candidates []Candidate
		want       int64
	}{
		{"no year, one exact title", parsemovie.Info{Title: "Die Sipf 2 Die Harter"}, hits("Die Sipf 2: Die Harter", "Die Sipf"), 1},
		{"no year, the provider's only hit ends the name", parsemovie.Info{Title: "Studio Ceh Ujrp Kelo Puxa of Loaf and Death"}, hits("Kelo Puxa of Loaf and Death"), 1},
		{"no year, a tail shared among several hits", parsemovie.Info{Title: "Studio Ceh Ujrp Kelo Puxa of Loaf and Death"}, hits("Kelo Puxa of Loaf and Death", "Other"), 0},
		{"no year, two films of that title", parsemovie.Info{Title: "Crash"}, hits("Crash", "Crash"), 0},
		{"folder ends with the provider title", parsemovie.Info{Title: "Almeeg of Vix 3 Dguzoli Haheix", Year: 2012}, hits("Dguzoli Haheix"), 1},
		{"folder begins the provider title", parsemovie.Info{Title: "Kajuh Xikkevuodp Kuruimebr", Year: 2012}, hits("Kajuh Xikkevuodp Kuruimebr: Delivery of Prodigious Bribe"), 1},
		{"articles inside the title and an apostrophe", parsemovie.Info{Title: "Agjupo from K.A", Year: 2012}, hits("Agjupo from K.A."), 1},
		{"a dropped apostrophe", parsemovie.Info{Title: "From Crpookmk As to HNK", Year: 2012}, hits("From Crpookmk A's to HNK"), 1},
		{"a single shared word is not enough", parsemovie.Info{Title: "Ihaol Zodiac", Year: 2012}, hits("Zodiac"), 0},
		{"another year is not taken", parsemovie.Info{Title: "Dguzoli Haheix Special", Year: 2013}, hits("Dguzoli Haheix"), 0},
	}
	for _, c := range cases {
		got, _, ok := pickCandidate(c.candidates, c.info)
		if (c.want != 0) != ok || got.TMDBID != c.want {
			t.Errorf("%s: picked %+v (%v), want id %d", c.name, got, ok, c.want)
		}
	}
}

func TestPlanUniversesJoinsPartsOfAUniverseAndKeepsWhatTMDBLacks(t *testing.T) {
	direct := map[string][]int64{
		"Q-alien":  {1, 2, 3},
		"Q-mcu":    {10, 11},
		"Q-phase1": {10, 11, 12},
		"Q-hero":   {11, 13},
		"Q-solo":   {20},
		"Q-trio":   {30, 31},
	}
	labels := map[string]string{"Q-alien": "Ihaol", "Q-mcu": "Marvel Cinematic Universe", "Q-phase1": "Phase One", "Q-hero": "Ikon Gag", "Q-solo": "Solo", "Q-trio": "Trio"}
	parents := map[string][]string{"Q-phase1": {"Q-mcu"}, "Q-hero": {"Q-mcu", "Q-multiverse"}}
	held := [][]int64{{1, 2}, {30, 31}}
	got := planUniverses(direct, labels, parents, held)
	want := []Universe{{QID: "Q-mcu", Name: "Marvel Cinematic Universe", Works: []int64{10, 11, 12, 13}}, {QID: "Q-alien", Name: "Ihaol", Works: []int64{1, 2, 3}}}
	if len(got) != 2 || got[1].QID != "Q-alien" || got[0].QID != "Q-mcu" || !reflect.DeepEqual(got[0].Works, want[0].Works) || !reflect.DeepEqual(got[1].Works, want[1].Works) {
		t.Fatalf("universes = %+v\nwant %+v: the phases and heroes join the Marvel one, Ihaol holds a film TMDB's collection lacks, a lone film and a TMDB collection's own films make none", got, want)
	}
}

func TestPlanUniversesNamesAComponentAfterItsTopNotAnArbitraryPart(t *testing.T) {
	direct := map[string][]int64{"Q-mcu": {1}, "Q-phase1": {2, 3}, "Q-mutants": {4, 5}, "Q-fox": {6}}
	labels := map[string]string{"Q-mcu": "Marvel Cinematic Universe", "Q-phase1": "Phase One", "Q-mutants": "Mutants", "Q-fox": "Fox Marvel"}
	parents := map[string][]string{"Q-phase1": {"Q-mcu"}, "Q-mutants": {"Q-mcu", "Q-fox"}}
	for range 50 {
		got := planUniverses(direct, labels, parents, nil)
		if len(got) != 1 || got[0].QID != "Q-mcu" || got[0].Name != "Marvel Cinematic Universe" {
			t.Fatalf("universes = %+v, want one named after Q-mcu", got)
		}
	}
}

func TestPickCandidateTakesTheExactTitleAndYearWhereverItRanksButAYearOffByOneOnlyNearTheTop(t *testing.T) {
	hits := []Candidate{
		{TMDBID: 1, Title: "Drag Me to Hell", Year: 2009}, {TMDBID: 2, Title: "In Hell", Year: 2003}, {TMDBID: 3, Title: "Catching Hell", Year: 2011},
		{TMDBID: 4, Title: "Hell", Year: 2011},
	}
	if pick, _, ok := pickCandidate(hits, parsemovie.Info{Title: "Hell", Year: 2011}); !ok || pick.TMDBID != 4 {
		t.Errorf("pick = %+v, %v; want id 4", pick, ok)
	}
	if _, _, ok := pickCandidate(hits, parsemovie.Info{Title: "Hell", Year: 2012}); ok {
		t.Error("a year off by one was taken from below the top three")
	}
}

func TestPickCandidateLeavesALesserNamesakeOfTheExactYearAndTheProvidersBestAYearOffToAPerson(t *testing.T) {
	hits := []Candidate{
		{TMDBID: 1, Title: "Harbour Lights", Year: 2012},
		{TMDBID: 2, Title: "Unrelated", Year: 2011},
		{TMDBID: 3, Title: "Harbour Lights", Year: 2011},
	}
	if pick, _, ok := (Resolver{}).pickByLength(t.Context(), 1, hits, parsemovie.Info{Title: "Harbour Lights", Year: 2011}); ok {
		t.Errorf("took %+v, want neither: the best hit is a year off and a lesser namesake has the exact year", pick)
	}
	alone := []Candidate{hits[0], hits[1]}
	if pick, _, ok := (Resolver{}).pickByLength(t.Context(), 1, alone, parsemovie.Info{Title: "Harbour Lights", Year: 2011}); !ok || pick.TMDBID != 1 {
		t.Errorf("without a namesake in the exact year the near hit is still taken, got %+v, %v", pick, ok)
	}
}

func TestPickCandidateReportsALooseConfidenceForAYearOffByOne(t *testing.T) {
	hits := []Candidate{{TMDBID: 1, Title: "Hell", Year: 2012}}
	if _, confidence, ok := pickCandidate(hits, parsemovie.Info{Title: "Hell", Year: 2011}); !ok || confidence != model.FolderLooseMatch {
		t.Errorf("year off by one: confidence %v, ok %v; want loose", confidence, ok)
	}
	hits = []Candidate{{TMDBID: 1, Title: "Hell", Year: 2011}}
	if _, confidence, ok := pickCandidate(hits, parsemovie.Info{Title: "Hell", Year: 2011}); !ok || confidence != model.FolderExactMatch {
		t.Errorf("exact: confidence %v, ok %v; want exact", confidence, ok)
	}
}

func TestPickCandidateTakesAFilmByItsOriginalTitleWhenTheReleaseIsNamedInThatLanguage(t *testing.T) {
	hits := []Candidate{{TMDBID: 1, Title: "Elexa & Friends: Save the Day", OriginalTitle: "Elexa & Amis : Au Bord de la Mer", Year: 2012}}
	got, confidence, ok := pickCandidate(hits, parsemovie.Info{Title: "Elexa Et Amis Au Bord De La Mer", Year: 2012})
	if !ok || got.TMDBID != 1 || confidence != model.FolderExactMatch {
		t.Errorf("picked %+v %v (%v), want the film at the exact match", got, confidence, ok)
	}
	if _, _, ok := pickCandidate(hits, parsemovie.Info{Title: "Elexa Et Amis Au Bord De La Mer", Year: 2016}); ok {
		t.Error("another year is not taken")
	}
	if _, _, ok := pickCandidate(hits, parsemovie.Info{Title: "Elexa Et Amis", Year: 2012}); ok {
		t.Error("a title that is only part of the original is not the whole of it")
	}
}

func TestPickCandidateTakesTheOneFilmOfTheYearThatDiffersOnlyInSayingTheMovie(t *testing.T) {
	hits := []Candidate{{TMDBID: 1, Title: "Quarry Lane Returns", Year: 2003}, {TMDBID: 2, Title: "Quarry Lane", Year: 2003}}
	info := parsemovie.Info{Title: "Quarry Lane The Movie", Year: 2003}
	if pick, confidence, ok := pickCandidate(hits, info); !ok || pick.TMDBID != 2 || confidence != model.FolderLooseMatch {
		t.Errorf("pick = %+v at %v (%t), want the film without the suffix", pick, confidence, ok)
	}
	for name, others := range map[string][]Candidate{
		"another year": {{TMDBID: 2, Title: "Quarry Lane", Year: 2004}},
		"two of them":  {{TMDBID: 3, Title: "Quarry Lane: The Series", Year: 2003}, {TMDBID: 2, Title: "Quarry Lane", Year: 2003}},
	} {
		if pick, _, ok := pickCandidate(others, info); ok {
			t.Errorf("%s: picked %+v, want none", name, pick)
		}
	}
}

// Radarr's service may know a film by its IMDb id only: it is offered under that id, never under TMDB's "0".
func TestIdentificationsNameAFilmByTheIDItHas(t *testing.T) {
	got := identifications([]Candidate{{TMDBID: 7, IMDbID: "tt7", Title: "Both"}, {IMDbID: "tt8", Title: "One"}})
	ids := [][2]string{{got[0].ExternalID.Provider, got[0].ExternalID.ExternalID}, {got[1].ExternalID.Provider, got[1].ExternalID.ExternalID}}
	if want := [][2]string{{ProviderTMDB, "7"}, {ProviderIMDb, "tt8"}}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if (Candidate{IMDbID: "tt7"}).is(Candidate{IMDbID: "tt8"}) || !(Candidate{TMDBID: 7, IMDbID: "tt7"}).is(Candidate{TMDBID: 7}) {
		t.Error("films are told apart by TMDB's id, else IMDb's")
	}
}
