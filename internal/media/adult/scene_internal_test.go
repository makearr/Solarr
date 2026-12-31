package adult

import "testing"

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
