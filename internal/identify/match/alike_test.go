package match

import "testing"

func TestNameAlike(t *testing.T) {
	for _, one := range []struct {
		typed, name string
		want        bool
	}{
		{"Zorblatz 2 The New Harbsur", "Zorblats 2: The New Harbour", true},
		{"The Seven Lanterns of Quillon The Marsh Adventure", "The Seven Lanterns of Quillon", true},
		{"Saltwynd Atlas", "Saltwind Atlas", true},
		{"Zorblats 3 The New Harbour", "Zorblats 2 The New Harbour", false},
		{"Zorblats The New Harbour", "Zorblats 2 The New Harbour", false},
		{"Copper Meridian", "Saltwind Atlas", false},
		{"Saltwind Atlas Of The Northern Reef", "Saltwind Atlas", false},
		{"Glim", "Glum", false},
		{"Cat Dog Eel Fox Gnu", "Cat Dog Eel", false},
	} {
		if _, got := NameAlike(one.typed, one.name); got != one.want {
			t.Errorf("NameAlike(%q, %q) = %t", one.typed, one.name, got)
		}
	}
}
