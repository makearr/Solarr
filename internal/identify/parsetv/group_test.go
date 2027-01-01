package parsetv

import "testing"

func TestReleaseGroupsUpstreamNames(t *testing.T) {
	for name, want := range map[string]string{
		"Night Shift (2021) S01 (1080p BluRay x265 10bit AAC 5.1 Tigole) [QxR]": "QxR",
		"Night Shift (2022) S01 (1080p BluRay x265 DDP 5.1 English - Abc TAoE)": "TAoE",
		"Copper Lantern (2020) [1080p] [WEBRip] [5.1] [YTS.MX]":                 "YTS.MX",
		"Copper Lantern (2012) (1080p BluRay x265 HEVC 10bit AC3 2.0 Anna)":     "Anna",
		"Night.Shift.S01E01.VOSTFR.1080p.WEB.x265.EAC3-Hveðrungr":               "Hveðrungr",
		"Copper.Lantern.2019.1080p.AMZN.WEB-Rip.DDP.5.1.HEVC":                   "",
		"Night Shift S01 [2160p REMUX] [HEVC HDR10+ TrueHD 7.1 24-bit Audio]":   "",
		"Copper.Lantern.2019.1080p.BDRip.X264.AC3-EVO-Obfuscation":              "EVO",
		"Copper.Lantern.2019.1080p.WEB-DL.H.264-Hub.mkv-[N-Z-B]-xpost":          "Hub",
	} {
		if got := ParseReleaseGroup(name); got != want {
			t.Errorf("%q: group %q, want %q", name, got, want)
		}
	}
}
