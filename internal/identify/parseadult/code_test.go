package parseadult_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestSceneCodes(t *testing.T) {
	for name, want := range map[string]string{
		"[QKMJ-649] Copper Lantern":    "QKMJ649",
		"QBP_123 Ada Vale.mkv":         "QBP123",
		"qbp123.mp4":                   "QBP123",
		"QSIS-001A.mp4":                "QSIS001",
		"FC2-PPV-1234567 Night":        "FC2PPV1234567",
		"Lantern.20.05.14.Ada.Vale":    "",
		"Movie 2019 1080p x264":        "",
		"[Lantern] Night - 2 (2020)":   "",
		"Season-01 Copper Lantern.mkv": "",
	} {
		if got := parseadult.Code(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
