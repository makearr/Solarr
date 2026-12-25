package nodeagent

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
)

// A library whose folder had no files when it was first looked for is found soon after its first scan, not a day later.
func TestDue(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	settled := &master{detected: at, rootsVersion: "1"}
	waiting := &master{detected: at, rootsVersion: "1", empty: true}
	for name, check := range map[string]struct {
		m      *master
		orders gen.NodeOrders
		after  time.Duration
		want   bool
	}{
		"nothing new":              {settled, gen.NodeOrders{RootsVersion: "1"}, time.Hour, false},
		"a day later":              {settled, gen.NodeOrders{RootsVersion: "1"}, detectEvery, true},
		"other root folders":       {settled, gen.NodeOrders{RootsVersion: "2"}, time.Second, true},
		"asked for":                {settled, gen.NodeOrders{RootsVersion: "1", Detect: true}, time.Second, true},
		"an empty folder, at once": {waiting, gen.NodeOrders{RootsVersion: "1"}, detectNew / 2, false},
		"an empty folder, soon":    {waiting, gen.NodeOrders{RootsVersion: "1"}, detectNew, true},
	} {
		if got := check.m.due(check.orders, "", at.Add(check.after)); got != check.want {
			t.Errorf("%s: due = %t, want %t", name, got, check.want)
		}
	}
}
