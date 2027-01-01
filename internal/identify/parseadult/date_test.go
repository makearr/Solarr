package parseadult_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestReleaseDatesInAnyLayout(t *testing.T) {
	for name, want := range map[string][3]string{
		"[Lantern] Ada Vale - Copper Night (September 25, 2025) [1080p]":         {"Lantern", "2025-09-25", "Ada Vale - Copper Night"},
		"Lantern - Ada Vale - A Costly Night (June 24, 2025) [1080p HEVC x265]":  {"Lantern", "2025-06-24", "Ada Vale - A Costly Night"},
		"[Lantern] The Sister - Ada Vale (2025-09-28) [2160p]":                   {"Lantern", "2025-09-28", "The Sister - Ada Vale"},
		"Lantern - Ada Vale - Copper Night (10.01.2024)":                         {"Lantern", "2024-01-10", "Ada Vale - Copper Night"},
		"[Lantern.com] Ada & Bea - Copper Night (18.05.2019) [2019 г., All, IR]": {"Lantern", "2019-05-18", "Ada & Bea - Copper Night"},
		"Lantern - 2017-08-04 - Copper Night. [WEBDL-480p]":                      {"Lantern", "2017-08-04", "Copper Night"},
		"[Lantern] 18.02.01 - Ada Vale - Copper Night [1080p]":                   {"Lantern", "2018-02-01", "Ada Vale - Copper Night"},
		"[Lantern] Ada Vale - Copper Night [10/16/2024, Tag, Tag]":               {"Lantern", "2024-10-16", "Ada Vale - Copper Night"},
		"www.tracker.org - Lantern - Ada Vale - Copper Night (July 22, 2025)":    {"Lantern", "2025-07-22", "Ada Vale - Copper Night"},
		"Copper Lantern Nights 2024-04-19 Ada Vale.mkv":                          {"Copper Lantern Nights", "2024-04-19", "Ada Vale"},
		"Copper Lantern 2024-04-19":                                              {},
		"A very long name of a scene somebody typed 2024-04-19 again":            {},
		"Lantern - Copper Night (31.02.2024)":                                    {},
	} {
		info, ok := parseadult.ParseRelease(name)
		got := [3]string{info.Studio, info.Date, info.Words}
		if !ok {
			got = [3]string{}
		}
		if got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestALibraryNameWithOnlyAGuessedStudioKeepsItsTitle(t *testing.T) {
	info, ok := parseadult.ParseName("Lantern - 2019-05-01 - Copper Night")
	if !ok || info.Studio != "" || info.Title != "Lantern - 2019-05-01 - Copper Night" {
		t.Errorf("got %+v", info)
	}
}
