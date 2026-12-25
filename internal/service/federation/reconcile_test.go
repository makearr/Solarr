package federation

import "testing"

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
	} {
		if got := PlanWork(one.local); got != one.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
