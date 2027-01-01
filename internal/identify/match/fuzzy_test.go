package match

import "testing"

func TestFuzzy(t *testing.T) {
	wanted := []string{"Quorv Plimber: The Vintle Cobble", "Zwölf Brundles", "Grimsby Vortel 3", "Skarnmoor", "Dax"}
	for claimed, want := range map[string]bool{
		"Quorv Plimber Vintle Cobble":           true,
		"Quorv Plimber The Movie Vintle Cobble": true,
		"QuorvPlimber - The Vintle Cobble":      true,
		"Quorv Plimber The Vintel Cobble":       true,
		"Zwoelf Brundles":                       true,
		"Grimsby Vortel III":                    true,
		"Grimsby Vortel":                        false,
		"Grimsby Vortel 4":                      false,
		"Skarnmoor Zwölf Brundles":              true,
		"Skarnmooor":                            false,
		"Dax":                                   false,
		"Skarnmoor The Series":                  true,
		"Skarnmoor: The Animated Series":        false,
		"Quorv Plimber":                         false,
		"Quorv Plimber The Vintle Cobble 2":     false,
	} {
		if _, got := Fuzzy(claimed, wanted, nil); got != want {
			t.Errorf("Fuzzy(%q) = %v, want %v", claimed, got, want)
		}
	}
}

func TestFuzzyLeavesAnotherKnownWorkAlone(t *testing.T) {
	wanted, others := []string{"Vortel Garden"}, []string{"Vortel Gardens"}
	if _, got := Fuzzy("Vortel Gardens", wanted, others); got {
		t.Error("a claim that names another work was taken")
	}
	if _, got := Fuzzy("Vortel Gardem", wanted, others); !got {
		t.Error("a typo naming no other work was not taken")
	}
}

func TestWrittenAs_ShortAndLongForms(t *testing.T) {
	for claimed, name := range map[string]string{
		"Amber Roads Vol. 2":      "Amber Roads Volume 2",
		"Amber Roads Pt. II":      "Amber Roads Part 2",
		"Mister Quell Returns":    "Mr Quell Returns",
		"Amber Roads Vol Fifteen": "Amber Roads Vol. 15",
	} {
		if _, ok := WrittenAs(claimed, []string{name}); !ok {
			t.Errorf("%q is not read as %q", claimed, name)
		}
	}
}
