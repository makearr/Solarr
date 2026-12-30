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
		got := ManualCommitter{choice: Choice{Monitor: c.chosen}}.monitorOf(library.Session{Origin: c.origin}, 1)
		if got != c.want {
			t.Errorf("monitorOf(%q, %q) = %q, want %q", c.chosen, c.origin, got, c.want)
		}
	}
}

func TestMonitorOf_ARowsOwnChoiceWins(t *testing.T) {
	m := ManualCommitter{choice: Choice{Monitor: "all", Monitors: map[int64]string{2: "future"}}}
	session := library.Session{Origin: library.ImportOriginManual}
	if first, second := m.monitorOf(session, 1), m.monitorOf(session, 2); first != "all" || second != "future" {
		t.Errorf("monitorOf = %q, %q; want all, future", first, second)
	}
}
