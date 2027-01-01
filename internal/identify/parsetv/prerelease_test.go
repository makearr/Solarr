package parsetv

import (
	"slices"
	"testing"
)

func TestPrereleaseSources(t *testing.T) {
	for name, want := range map[string]string{
		"Copper Lantern (2022) New HDCAMRip 1080p":         "cam",
		"Copper.Lantern.2022.1080p.HQCAM.x264-GRP":         "cam",
		"Copper.Lantern.2022.CAM.x264-GRP":                 "cam",
		"Copper Lantern 2017 720p TSRip":                   "telesync",
		"Copper.Lantern.2019.TS.XviD-GRP":                  "telesync",
		"Copper.Lantern.2019.HDTC.x264-GRP":                "telecine",
		"Copper.Lantern.2019.DVDSCR.XviD-GRP":              "screener",
		"Copper.Lantern.2019.WORKPRINT.XviD-GRP":           "workprint",
		"Copper.Lantern.2019.R5.XviD-GRP":                  "regional",
		"Copper.Lantern.2019.COMPLETE.BLURAY-GRP":          "brdisk",
		"Copper.Lantern.2019.1080p.Blu-ray.AVC.DTS-HD-GRP": "bluray",
		"Copper.Lantern.2019.1080p.Blu-ray.HEVC.DTS-HD":    "bluray",
		"Copper.Lantern.2019.1080p.Blu-ray.AVC.BDMV-GRP":   "brdisk",
		"Copper.Lantern.2019.UHD.BD66-GRP":                 "brdisk",
		"Copper.Lantern.2019.Blu-ray.UNTOUCHED-GRP":        "brdisk",
		"Copper.Lantern.2019.Blu-ray.AVC.Menu-GRP":         "brdisk",
		"The.Menu.2019.1080p.Blu-ray.AVC-GRP":              "bluray",
		"Copper.Lantern.2019.BDISO":                        "brdisk",
		"Copper.Lantern.2019.DVD-R.PAL-GRP":                "dvdr",
		"Cam (2018) 1080p WEB-DL":                          "webdl",
		"The.Cam.and.the.TS.2018.1080p.BluRay.x264-GRP":    "bluray",
		"Night.Shift.S01E03.The.Cam.720p.HDTV.x264-GRP":    "hdtv",
		"Night.Shift.S01E03.TS.Eliot.1080p.WEB.h264-GRP":   "webdl",
		"Copper.Lantern.2019.1080p.WEB-DL.x264-TS":         "webdl",
		"Copper.Lantern.2019.1080p.BluRay.REMUX.AVC-GRP":   "bluray",
		"Copper.Lantern.2019.1080p.BluRay.x264-GRP":        "bluray",
		"Copper Lantern 2019 1080p.ts":                     "",
		"Regional.Affairs.S02E01.1080p.WEB.h264-GRP":       "webdl",
	} {
		if got := ParseClaims(name).Source; got != want {
			t.Errorf("%q: source %q, want %q", name, got, want)
		}
	}
}

func TestQualitySpellings(t *testing.T) {
	for name, want := range map[string]struct {
		source string
		lines  int
	}{
		"Copper.Lantern.2019.1080p.MBluRay.x264-GRP":     {"bluray", 1080},
		"Copper.Lantern.2019.German.DL.1080p.UHD2BD-GRP": {"bluray", 1080},
		"Copper.Lantern.2019.1080p.UHDBDRip.AV1-GRP":     {"bdrip", 1080},
		"Copper.Lantern.S01E02.[Bluray1080p].mkv":        {"bluray", 1080},
		"[grp] Copper Lantern v3 [BD720p][03192D4C]":     {"bluray", 720},
		"Copper.Lantern.2019.2160p.Hybrid.WEB.DV-GRP":    {"webdl", 2160},
		"Copper.Lantern.2019.2160p.HDR.WEB.EAC3.5.1-GRP": {"webdl", 2160},
		"Copper Lantern 2026 WEB-DL 4k H266 AAC-GRP":     {"webdl", 2160},
		"Copper Lantern (2021) [Remux-2160p x265]-GRP":   {"bluray", 2160},
		"Copper.Lantern.S13E11.German.AmazonSD.h264-GRP": {"webdl", 480},
	} {
		got := ParseClaims(name)
		if got.Source != want.source || got.Resolution != want.lines {
			t.Errorf("%q: %s %d, want %s %d", name, got.Source, got.Resolution, want.source, want.lines)
		}
	}
}

func TestLanguageCodesBehindTheTitle(t *testing.T) {
	for name, want := range map[string][]string{
		"Copper.Lantern.2019.FRA.1080p.WEB-GRP":            {"fr"},
		"Copper.Lantern.2019.GER-DE.1080p.WEB-GRP":         {"de"},
		"Copper.Lantern.2019.VOSTFR.VFF":                   {"fr"},
		"Copper.Lantern.2019.Tamil.Telugu.1080p-GRP":       {"ta", "te"},
		"Copper.Lantern.2019.JPN.KOR.1080p-GRP":            {"ja", "ko"},
		"Copper.Lantern.2019.1080p.Eng.Fre.Ger.Ita.Subs-G": nil,
		"The.Irish.Lantern.GER.Story.2019.1080p.WEB-GRP":   nil,
	} {
		if got := ParseLanguages(name); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
