package comic

import "testing"

func TestBareNumberIsTheIssue(t *testing.T) {
	ev := evidenceOfPath("Harbour Lights (2019)/007.cbz", Facts{})
	keys := PartKeys(claimsOfPath("Harbour Lights (2019)/007.cbz", Facts{}), false)
	if ev.Series != "Harbour Lights" || len(keys) != 1 || keys[0].MediaRef != "issue:7" {
		t.Errorf("series %q, keys %+v", ev.Series, keys)
	}
}
