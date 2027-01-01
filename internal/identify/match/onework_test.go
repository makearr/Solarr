package match

import "testing"

func TestNamesOneWork(t *testing.T) {
	names := []string{"Zorblat Saga", "Kyoshin no Zorb"}
	for claimed, want := range map[string]bool{
		"Zorblat Saga Kyoshin no Zorb":                  true,
		"Zorblat Saga Kyoshin no Zorb The Final Season": true,
		"Zorblat Saga AKA Kyoshin no Zorb":              true,
		"Zorblat Saga (Kyoshin no Zorb)":                true,
		"Zorblat Saga / Kyoshin no Zorb":                true,
		"Zorblat Saga Season 4":                         true,
		"Zorblat Saga":                                  false,
		"Zorblat Saga Zorblat Saga":                     false,
		"Zorblat Saga Junior High":                      false,
		"The Final Season":                              false,
		"Zorblat Saga A Special Look":                   false,
	} {
		if got := NamesOneWork(claimed, names); got != want {
			t.Errorf("NamesOneWork(%q) = %t", claimed, got)
		}
	}
}
