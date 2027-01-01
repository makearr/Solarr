package releasename

import "testing"

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"Quillon Harbor – Amber Roads":    "Quillon Harbor - Amber Roads",
		"Quillon Harbor — Amber Roads":    "Quillon Harbor - Amber Roads",
		"Quillon Harbor−Amber Roads":      "Quillon Harbor-Amber Roads",
		"Quillon Harbor—Amber Roads":      "Quillon Harbor - Amber Roads",
		"Amber Roads (1998–2001)":         "Amber Roads (1998-2001)",
		"Amber‐Roads":                     "Amber-Roads",
		"Quell&#039;s Amber &amp; Roads":  "Quell's Amber & Roads",
		"Quillon.Harbor-Amber.Roads-2019": "Quillon.Harbor-Amber.Roads-2019",
	} {
		if got := Plain(in); got != want {
			t.Errorf("Plain(%q) = %q, want %q", in, got, want)
		}
	}
}
