package library

import (
	"slices"
	"testing"
)

func TestOtherNames(t *testing.T) {
	got := otherNames("Blue Harbor", []string{" Blauer Hafen ", "blue harbor", "Blauer Hafen", "", "Port Bleu"})
	if want := []string{"Blauer Hafen", "Port Bleu"}; !slices.Equal(got, want) {
		t.Fatalf("otherNames = %q, want %q", got, want)
	}
}
