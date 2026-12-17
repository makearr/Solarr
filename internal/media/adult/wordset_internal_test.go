package adult

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestPickCandidateTakesTheSameDayAndStudioSceneWhoseTitleHoldsTheSameWordsInAnotherOrder(t *testing.T) {
	candidates := []Candidate{
		{IDs: IDs{StashDB: "a"}, Title: "Rae and Sam Meet", Date: "2021-03-04", Studio: "Night Studio"},
		{IDs: IDs{StashDB: "b"}, Title: "Rae and Sam Meet", Date: "2021-03-05", Studio: "Night Studio"},
	}
	info := parseadult.Info{Title: "Sam and Rae Meet", Date: "2021-03-04", Studio: "Night Studio"}
	if pick, _, ok := pickCandidate(candidates, info); !ok || pick.IDs.StashDB != "a" {
		t.Errorf("pick = %+v, %v; want a", pick, ok)
	}
	info.Studio = "Other Studio"
	if _, _, ok := pickCandidate(candidates, info); ok {
		t.Error("another studio's day was taken")
	}
	twice := []Candidate{candidates[0], {IDs: IDs{StashDB: "c"}, Title: "Sam and Rae Meet", Date: "2021-03-04", Studio: "Night Studio"}}
	info.Studio = "Night Studio"
	info.Title = "Rae Sam and Meet"
	if _, _, ok := pickCandidate(twice, info); ok {
		t.Error("two scenes of the same words and day were guessed between")
	}
}
