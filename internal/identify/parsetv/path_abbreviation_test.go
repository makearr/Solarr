package parsetv_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/parsetv"
)

func TestParsePathReadsAnAbbreviatedFileNameByItsFolder(t *testing.T) {
	for path, series := range map[string]string{
		"Amber.Hall.S02.1080p-GRP/amh.203.mkv":          "Amber Hall",
		"Amber.Hall.S02.1080p-GRP/Night.Jar.S02E03.mkv": "Night Jar",
		"Amber.Hall.S01.1080p-GRP/amh.203.mkv":          "amh",
	} {
		got, ok := parsetv.ParsePath(path, time.Time{})
		if !ok || got.SeriesTitle != series {
			t.Errorf("ParsePath(%q) = %q, %v; want %q", path, got.SeriesTitle, ok, series)
		}
	}
}
