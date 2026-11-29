package apiserver

import "testing"

func TestSizeBinOf_SortsBySharedOfTheTargetSize(t *testing.T) {
	for ratio, want := range map[float64]string{
		0.10: "under_50", 0.499: "under_50", 0.50: "50_to_80", 0.79: "50_to_80", 0.80: "80_to_120", 1.0: "80_to_120", 1.19: "80_to_120",
		1.20: "120_to_200", 1.99: "120_to_200", 2.0: "over_200", 5: "over_200",
	} {
		if got := sizeBinOf(ratio); got != want {
			t.Errorf("sizeBinOf(%v) = %q, want %q", ratio, got, want)
		}
	}
}
