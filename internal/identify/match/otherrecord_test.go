package match

import "testing"

func TestMissingWordsCountsWhatOneTitleLacksOfTheOther(t *testing.T) {
	for _, c := range []struct {
		wanted, claimed string
		lacked, added   int
	}{
		{"Orchard Live", "Orchard", 1, 0},
		{"Paper Lantern", "Paper Harbour", 1, 1},
		{"Paper Lantern", "Paper Lanterm", 0, 0},
		{"Night Ledger, Volume 2", "Night Ledger Vol 2", 0, 0},
		{"Night Ledger Vol 2", "Night Ledger Vol 3", 1, 1},
		{"Night Ledger", "NightLedger", 0, 0},
		{"Night Ledger", "Night Ledger Deluxe Edition", 0, 0},
	} {
		if lacked, added := MissingWords(c.wanted, c.claimed); lacked != c.lacked || added != c.added {
			t.Errorf("MissingWords(%q, %q) = %d, %d; want %d, %d", c.wanted, c.claimed, lacked, added, c.lacked, c.added)
		}
	}
}
