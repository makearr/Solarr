package importjob

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestMonitorOf(t *testing.T) {
	cases := []struct{ chosen, origin, want string }{
		{"", library.ImportOriginManual, ""},
		{"", library.ImportOriginWatched, "none"},
		{"", library.ImportOriginClient, "none"},
		{"all", library.ImportOriginWatched, "all"},
		{MonitorLibrary, library.ImportOriginWatched, ""},
	}
	for _, c := range cases {
		got := ManualCommitter{choice: Choice{Monitor: c.chosen}}.monitorOf(library.Session{Origin: c.origin})
		if got != c.want {
			t.Errorf("monitorOf(%q, %q) = %q, want %q", c.chosen, c.origin, got, c.want)
		}
	}
}
