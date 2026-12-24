package download_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

func TestPeerSpeeds_RemembersAnHourAndSoManyPeers(t *testing.T) {
	start := time.Unix(1_000_000, 0)
	peers := &download.PeerSpeeds{}
	peers.Observe("a", 10, start)
	peers.Observe("idle", 0, start)
	if speed, ok := peers.Of("a", start.Add(time.Hour)); !ok || speed != 10 {
		t.Errorf("after an hour: %d %v", speed, ok)
	}
	if _, ok := peers.Of("a", start.Add(time.Hour+time.Second)); ok {
		t.Error("kept longer than an hour")
	}
	if _, ok := peers.Of("idle", start); ok {
		t.Error("a speed of nothing was kept")
	}
	for i := range 511 {
		peers.Observe(strconv.Itoa(i), 5, start.Add(time.Duration(i+1)*time.Second))
	}
	peers.Observe("0", 6, start.Add(time.Hour))
	if _, ok := peers.Of("a", start); !ok {
		t.Error("512 peers do not fit")
	}
	peers.Observe("one more", 5, start.Add(time.Hour))
	if _, ok := peers.Of("a", start); ok {
		t.Error("the longest unseen peer stayed")
	}
	if _, ok := peers.Of("1", start); !ok {
		t.Error("another peer went with it")
	}
	var none *download.PeerSpeeds
	none.Observe("a", 1, start)
	if _, ok := none.Of("a", start); ok {
		t.Error("a nil one remembers")
	}
}
