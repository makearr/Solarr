package tv

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestUnitFolder_ABareFolderNeverOutranksTheFile(t *testing.T) {
	m := Matcher{Clock: clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))}
	for directory, want := range map[string]string{"a": "", "downloads": "", "Zorblat Quest": "Zorblat Quest"} {
		unit := inspect.Unit{Directory: directory, Media: []inspect.File{{RelPath: directory + "/Saltwind.Atlas.S01E02.1080p.mkv"}}}
		if got := m.unitFolder("/downloads/x", unit); got != want {
			t.Errorf("unitFolder(%q) = %q, want %q", directory, got, want)
		}
	}
}
