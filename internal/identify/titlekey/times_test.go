package titlekey

import "testing"

func TestAMultiplicationSignReadsAsTheLetter(t *testing.T) {
	if got, want := Fold("Night × Harbor", Words), "night x harbor"; got != want {
		t.Errorf("Fold = %q, want %q", got, want)
	}
	if got, want := Fold("Night×Harbor", Compact), "nightxharbor"; got != want {
		t.Errorf("Fold = %q, want %q", got, want)
	}
}
