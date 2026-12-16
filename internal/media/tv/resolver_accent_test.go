package tv

import "testing"

func TestPlainTitleKey_AccentsAndAmpersandsMeetPlainSpellings(t *testing.T) {
	if plainTitleKey("Café Étoile & Co") != plainTitleKey("cafe etoile and co") || plainTitleKey("Café") == plainTitleKey("Cafe Two") {
		t.Errorf("keys %q %q", plainTitleKey("Café Étoile & Co"), plainTitleKey("cafe etoile and co"))
	}
}
