package releasefacts_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
)

func TestOnlyANameStatingSourceAndGroupIsARelease(t *testing.T) {
	want := library.NameRelease{Title: "Example.Show.S01E01.PROPER.1080p.WEB-DL.H.264-GRP", Source: "webdl", Group: "GRP", Revision: 2}
	got, ok := releasefacts.FromName("Example Show/Season 1/Example.Show.S01E01.PROPER.1080p.WEB-DL.H.264-GRP.mkv")
	if !ok || got != want {
		t.Errorf("got %+v (%v), want %+v", got, ok, want)
	}
	for _, name := range []string{"Example Show - S01E01 - Pilot.mkv", "Example.Show.S01E01.1080p.WEB-DL.mkv", "Example Show - S01E01-GRP.mkv"} {
		if got, ok := releasefacts.FromName(name); ok {
			t.Errorf("%s: read as %+v, want nothing", name, got)
		}
	}
}
