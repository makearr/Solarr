package tv

import "testing"

func TestAirTimeText_NamesAMissingZone(t *testing.T) {
	for want, at := range map[string]AirTime{
		"06:00 (zone unknown)":        {Hour: 6},
		"21:30 Europe/London":         {Hour: 21, Minute: 30, Timezone: "Europe/London"},
		"21:30 Europe/London (guess)": {Hour: 21, Minute: 30, Timezone: "Europe/London", Guessed: true},
	} {
		if got := airTimeText(at); got != want {
			t.Errorf("airTimeText(%+v) = %q, want %q", at, got, want)
		}
	}
}
