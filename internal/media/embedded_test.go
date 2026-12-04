package media_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/media"
)

func TestEmbeddedArtworkAddress_RoundTripsAndRefusesEverythingElse(t *testing.T) {
	if got := media.EmbeddedArtworkAddress(42); got != "embedded:work-42" {
		t.Fatalf("address = %q, want embedded:work-42", got)
	}
	type parsed struct {
		WorkID int64
		OK     bool
	}
	for address, want := range map[string]parsed{
		"embedded:work-42":            {42, true},
		"embedded:work-0":             {},
		"embedded:work--3":            {},
		"embedded:work-+3":            {},
		"embedded:work-007":           {},
		"embedded:work-":              {},
		"embedded:work-4x":            {},
		"embedded:person-4":           {},
		"https://example.test/a.jpg":  {},
		"xembedded:work-42":           {},
		"embedded:work-42/../work-43": {},
	} {
		workID, ok := media.ParseEmbeddedArtworkAddress(address)
		if got := (parsed{workID, ok}); got != want {
			t.Errorf("parse %q = %+v, want %+v", address, got, want)
		}
	}
}
