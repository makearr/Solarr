package parsetv

import "testing"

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
		"Copper.Lantern.2019.1080p.Blu-ray.AVC.DTS-HD-GRP": "brdisk",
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
