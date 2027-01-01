package comic

import (
	"testing"
	"time"
)

func TestTheWaitForComicsOrgIsSaidInPlainWords(t *testing.T) {
	next := time.Date(2027, 1, 2, 1, 16, 0, 0, time.Local)
	module := Module{Waiting: func() SourceWait { return SourceWait{Series: 3, Next: next} }}
	checks := module.HealthChecks(1)
	want := "comics.org allows 30 requests an hour without a login; a free account allows thousands a day. 3 series are waiting."
	if len(checks) != 1 || checks[0].Message != want || checks[0].Link != "/settings/metadata" || !checks[0].Until.Equal(next) {
		t.Fatalf("checks = %+v", checks)
	}
	module.Waiting = func() SourceWait { return SourceWait{Series: 3} }
	if checks := module.HealthChecks(1); len(checks) != 0 {
		t.Errorf("nothing held back: %+v", checks)
	}
}
