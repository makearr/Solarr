package apiserver

import "testing"

func TestHumanizeJobType_DropsTheNamespaceAndSpellsWords(t *testing.T) {
	for raw, want := range map[string]string{"library.webhook_deliver": "Webhook deliver", "scan": "Scan", "a.b.c_d": "B c d"} {
		if got := humanizeJobType(raw); got != want {
			t.Errorf("humanizeJobType(%q) = %q, want %q", raw, got, want)
		}
	}
}
