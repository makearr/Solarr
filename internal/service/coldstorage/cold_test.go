package coldstorage

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

func TestJudgeCold(t *testing.T) {
	now := time.Unix(1_000*24*3600, 0)
	ago := func(days int) int64 { return now.Add(-time.Duration(days) * day).Unix() }
	rules := settings.PeerLibrary{ColdNext: 2, ColdNewDays: 30, ColdWatchedDays: 7}
	var work library.ColdWork
	// Nine episodes added long ago; the first watched long ago, the second lately, the third started.
	for at := int64(1); at <= 9; at++ {
		ref := "e" + string(rune('0'+at))
		work.Pieces = append(work.Pieces, library.ColdPiece{ID: at, Ref: ref})
		work.Files = append(work.Files, library.ColdFile{ItemID: 1, MediaObjectID: at, Ref: ref, Size: 1e9, AddedAt: ago(100)})
	}
	work.Files[8].AddedAt = ago(3)
	work.Watch = []library.ColdWatch{{PartID: 1, Played: true, LastPlayed: ago(20)}, {PartID: 2, Played: true, LastPlayed: ago(2)}, {PartID: 3, Started: true, LastPlayed: ago(1)}}
	hot := func(units []ColdUnit) string {
		out := ""
		for _, unit := range units {
			if unit.Hot {
				out += unit.Ref + " "
			}
		}
		return out
	}
	if got := hot(JudgeCold(1, work, rules, now)); got != "e2 e3 e4 e5 e9 " {
		t.Errorf("hot = %q", got)
	}
	limited := JudgeCold(1, work, rules, now)
	LimitCold(limited, 2)
	// The started one is never given up; the oldest of the others go first.
	if got := hot(limited); got != "e3 e9 " {
		t.Errorf("hot within 2 GB = %q", got)
	}
	work.Pinned = true
	pinned := JudgeCold(1, work, rules, now)
	LimitCold(pinned, 1)
	if len(ColdLeaving(pinned)) != 0 {
		t.Errorf("a pinned work loses %v", ColdLeaving(pinned))
	}
}

// A file holding several parts leaves only when none of them is hot.
func TestColdLeaving(t *testing.T) {
	file := library.ColdFile{MediaObjectID: 4}
	units := []ColdUnit{{Ref: "a", Files: []library.ColdFile{file}}, {Ref: "b", Files: []library.ColdFile{file}, Hot: true}}
	if got := ColdLeaving(units); len(got) != 0 {
		t.Errorf("leaving = %v", got)
	}
	units[1].Hot = false
	if got := ColdLeaving(units); len(got) != 1 {
		t.Errorf("leaving = %v", got)
	}
}

func TestColdUseBusy(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	free := ColdUse{Names: 1}
	for name, one := range map[string]struct {
		use  ColdUse
		want ColdBusy
	}{
		"free":            {free, ""},
		"converting":      {ColdUse{Names: 1, Converting: true}, ColdConverting},
		"playing":         {ColdUse{Names: 1, Playing: true}, ColdPlaying},
		"played lately":   {ColdUse{Names: 1, LastPlayed: now.Add(-time.Hour).Unix()}, ColdPlaying},
		"seeding":         {ColdUse{Names: 2}, ColdSeeding},
		"links not known": {ColdUse{}, ColdSeeding},
	} {
		if got := one.use.Busy(now); got != one.want {
			t.Errorf("%s = %q, want %q", name, got, one.want)
		}
	}
}
