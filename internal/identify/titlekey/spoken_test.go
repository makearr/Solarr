package titlekey

import "testing"

func TestSpoken(t *testing.T) {
	for _, pair := range [][2]string{
		{"ember roads book two", "ember roads book 2"},
		{"ember roads pt ii", "ember roads part 2"},
		{"ember roads volume v", "ember roads vol 5"},
		{"mister quell", "mr quell"},
		{"rocky iii", "rocky 3"},
	} {
		if got, want := Spoken(pair[0]), Spoken(pair[1]); got != want {
			t.Errorf("Spoken(%q) = %q, Spoken(%q) = %q", pair[0], got, pair[1], want)
		}
	}
	for _, apart := range [][2]string{{"seven tides", "7 tides"}, {"i robot", "1 robot"}, {"book two", "book 3"}} {
		if Spoken(apart[0]) == Spoken(apart[1]) {
			t.Errorf("%q and %q read alike", apart[0], apart[1])
		}
	}
}
