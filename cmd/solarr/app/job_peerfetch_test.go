package app

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestStagedName_NeverFollowsThePeersPath(t *testing.T) {
	for path, want := range map[string][3]string{
		"Some Show/Season 1/e1.mkv": {"e1.mkv", "Some Show/Season 1", "true"},
		"film.mkv":                  {"film.mkv", "", "true"},
		"../../../etc/passwd":       {"passwd", "etc", "true"},
		"..":                        {"", "", "false"},
		"":                          {"", "", "false"},
	} {
		name, folder, ok := stagedName(path)
		got := "false"
		if ok {
			got = "true"
		}
		if [3]string{name, folder, got} != want {
			t.Errorf("%q: %q %q %v", path, name, folder, ok)
		}
	}
}

func TestImportOutcome(t *testing.T) {
	done := library.Session{State: library.ImportDone, UnitsCommitted: 1}
	for name, one := range map[string]struct {
		sessions []library.Session
		want     peerImport
	}{
		"not started":          {nil, peerImportOpen},
		"running":              {[]library.Session{{State: library.ImportInspecting}}, peerImportOpen},
		"held for review":      {[]library.Session{{State: library.ImportDone, UnitsQueued: 1}}, peerImportRefused},
		"waiting for a root":   {[]library.Session{{State: library.ImportDone, UnitsWaiting: 1}}, peerImportOpen},
		"placed":               {[]library.Session{done}, peerImportPlaced},
		"refused":              {[]library.Session{{State: library.ImportFailed}}, peerImportRefused},
		"placed after failing": {[]library.Session{{State: library.ImportFailed}, done}, peerImportPlaced},
	} {
		if got := importOutcome(one.sessions); got != one.want {
			t.Errorf("%s: %d, want %d", name, got, one.want)
		}
	}
}
