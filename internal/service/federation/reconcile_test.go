package federation

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestPlanWork(t *testing.T) {
	for name, one := range map[string]struct {
		local Local
		want  SyncAction
	}{
		"new":                   {Local{HasIDs: true}, SyncAdd},
		"held":                  {Local{HasIDs: true, Held: []int64{1}}, SyncUpdate},
		"two of them":           {Local{HasIDs: true, Held: []int64{1, 2}}, SyncAmbiguous},
		"removed here":          {Local{HasIDs: true, Seen: true}, SyncDeclined},
		"declined":              {Local{HasIDs: true, Declined: true}, SyncDeclined},
		"added again by hand":   {Local{HasIDs: true, Declined: true, Seen: true, Held: []int64{3}}, SyncUpdate},
		"nothing to know it by": {Local{}, SyncNoIDs},
		"in another library":    {Local{HasIDs: true, Elsewhere: []int64{1}}, SyncElsewhere},
		"copied from another":   {Local{HasIDs: true, Elsewhere: []int64{1}, Copy: true, Seen: true, Declined: true}, SyncAdd},
		"two elsewhere":         {Local{HasIDs: true, Elsewhere: []int64{1, 2}, Copy: true}, SyncAmbiguous},
		"copy, removed here":    {Local{HasIDs: true, Elsewhere: []int64{1}, Copy: true, Removed: true}, SyncDeclined},
	} {
		if got := PlanWork(one.local); got != one.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestLeftToPeer(t *testing.T) {
	for name, one := range map[string]struct {
		acquire                  settings.PeerAcquire
		files, self, peer, waits bool
	}{
		"either searches":          {settings.PeerAcquireEither, true, true, true, false},
		"mine searches":            {settings.PeerAcquireMe, true, true, true, false},
		"theirs waits":             {settings.PeerAcquirePeer, true, true, true, true},
		"theirs is gone":           {settings.PeerAcquirePeer, true, true, false, false},
		"theirs but no files":      {settings.PeerAcquirePeer, false, true, true, false},
		"nothing to download with": {settings.PeerAcquireEither, true, false, true, true},
		"neither can":              {settings.PeerAcquireEither, true, false, false, false},
	} {
		if got := LeftToPeer(one.acquire, one.files, one.self, one.peer); got != one.waits {
			t.Errorf("%s: %v", name, got)
		}
	}
}
