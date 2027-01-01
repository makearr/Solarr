package adult

import (
	"math"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestADatedReleaseIsTheSceneUnlessItNumbersAnotherPart(t *testing.T) {
	w := wanted{title: "Chapter 3 - Evenings", studio: "Night Studio", date: "2020-05-14", performers: []string{"Mara Quell"}}
	for name, want := range map[string]bool{
		"[Night Studio] 2020-05-14 Chapter 3 - Evenings":    true,
		"[Studio Network] 2020-05-14 Chapter 3 - Evenings":  true,
		"[Night Studio] 2020-05-14 Chapter 2 - Evenings":    false,
		"[Night Studio] 2020-05-15 Chapter 3 - Evenings":    false,
		"[Night Studio] 2020-05-14 Another Scene":           false,
		"NightStudio 20 05 14 Chapter 2 Evenings XXX-GRP":   false,
		"NightStudio 20 05 14 Mara Quell XXX 1080p MP4-GRP": true,
	} {
		if got := w.isTheScene(name); got != want {
			t.Errorf("isTheScene(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestASceneCodeNamesTheScene(t *testing.T) {
	w := wanted{title: "Copper Lantern", studio: "Lantern", date: "2020-05-14", code: "QKMJ-649"}
	for name, want := range map[string]bool{"[QKMJ-649] Another Title": true, "QKMJ_649A.mp4": true, "[QKMJ-650] Another Title": false} {
		if got := w.isTheScene(name); got != want {
			t.Errorf("isTheScene(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestACandidateWithTheNamesCodeIsPicked(t *testing.T) {
	info := parseadult.Info{Title: "QKMJ-649", Code: "QKMJ649"}
	candidates := []Candidate{{Title: "Copper Lantern", Listed: Scene{Code: "qkmj-649"}}, {Title: "QKMJ-649", Listed: Scene{Code: "QKMJ-650"}}}
	pick, confidence, ok := pickCandidate(candidates, info)
	if !ok || pick.Title != "Copper Lantern" || confidence != model.FolderExactMatch {
		t.Errorf("got %q %v %v", pick.Title, confidence, ok)
	}
}

func TestANearPhashOfAnotherLengthSaysSo(t *testing.T) {
	hit := PhashHit{Scene: Scene{IDs: IDs{StashDB: "a"}, DurationSec: 1800}, Distance: 4}
	for seconds, want := range map[int]float64{1801: 0.6, 600: 0.4, 0: 0.6} {
		got := phashIdentifications([]PhashHit{hit}, seconds)[0].Confidence
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%d s: confidence %v, want %v", seconds, got, want)
		}
	}
}

func TestAReleaseMayUseAnotherNameOfTheStudioOrPerformer(t *testing.T) {
	w := wanted{title: "Copper Lantern", studio: "Night Studio", date: "2020-05-14", performers: []string{"Mara Quell"},
		studioAliases: []string{"Dusk Works", "NS"}, performerAliases: []string{"Vera Moss"}}
	for name, want := range map[string]bool{
		"DuskWorks.20.05.14.Someone.XXX.1080p": true,
		"Other.20.05.14.Vera.Moss.XXX.1080p":   true,
		"Other.20.05.15.Vera.Moss.XXX.1080p":   false,
		"Dusk Works Copper Lantern 1080p":      true,
		"NS Copper Lantern 1080p":              false,
	} {
		if got := w.isTheScene(name); got != want {
			t.Errorf("isTheScene(%q) = %v, want %v", name, got, want)
		}
	}
}
