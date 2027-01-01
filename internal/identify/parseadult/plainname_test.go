package parseadult_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestParseName_APlainNameLosesItsTechnicalHalf(t *testing.T) {
	for name, want := range map[string]parseadult.Info{
		"Zorblat.Quest.2021.1080p.WEB-DL.H264-GRPX": {Title: "Zorblat Quest", Year: 2021, Raw: "Zorblat Quest 2021 1080p WEB-DL H264-GRPX"},
		"Zorblat.Quest.XXX.720p.MP4-GRPX":           {Title: "Zorblat Quest", Raw: "Zorblat Quest XXX 720p MP4-GRPX"},
		"Zorblat Quest 2021":                        {Title: "Zorblat Quest 2021"},
		"Zorblat XXX - Saltwind Atlas":              {Title: "Zorblat XXX - Saltwind Atlas"},
	} {
		if got, _ := parseadult.ParseName(name); got != want {
			t.Errorf("ParseName(%q) = %+v, want %+v", name, got, want)
		}
	}
}
