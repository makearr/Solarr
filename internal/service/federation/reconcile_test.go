package federation

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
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

func TestPlanParts(t *testing.T) {
	part := func(id int64, ref, external string, monitored bool) instancelink.Part {
		return instancelink.Part{ID: id, Ref: ref, ExternalIDs: map[string]string{"tvdb:episode": external}, Monitored: monitored}
	}
	// Ours: 1 on, 2 and 3 off; 4 and 5 share an id.
	ours := []instancelink.Part{part(1, "s01e01", "a", true), part(2, "s01e02", "b", false), part(3, "s01e03", "c", false),
		part(4, "s01e04", "d", false), part(5, "s01e05", "d", false)}
	// Theirs number the second season's way; the ids name the same episodes.
	theirs := []instancelink.Part{part(0, "s02e01", "a", false), part(0, "s02e02", "b", true), part(0, "s02e03", "c", true),
		part(0, "s01e05", "d", true), part(0, "s09e09", "z", false)}
	for name, one := range map[string]struct {
		lastOff []string
		added   bool
		on, off []int64
	}{
		"first seen": {nil, false, []int64{2, 3, 5}, nil},
		// Only what was off there and is on now is taken over: ours switched off since stays off.
		"turned on there": {[]string{"s02e02"}, false, []int64{2}, nil},
		"unchanged":       {[]string{}, false, nil, nil},
		"just added":      {nil, true, nil, []int64{1}},
	} {
		on, off, nowOff := PlanParts(theirs, ours, one.lastOff, one.added)
		if !reflect.DeepEqual(on, one.on) || !reflect.DeepEqual(off, one.off) || !reflect.DeepEqual(nowOff, []string{"s02e01", "s09e09"}) {
			t.Errorf("%s: on %v off %v then off %v", name, on, off, nowOff)
		}
	}
}
