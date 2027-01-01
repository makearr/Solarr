package monitoring

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
)

type heldScopes map[string]time.Time

func (h heldScopes) PausedAt(scope string) (time.Time, bool) {
	at, held := h[scope]
	return at, held
}

func TestPausedTasks_SayWhatIsHeldSinceWhenAndHowItEnds(t *testing.T) {
	early, late := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	tasks := func() []jobs.Task {
		return []jobs.Task{{Key: "hunt", Name: "Search"}, {Key: "rss", Name: "RSS sync"}, {Key: "scan", Name: "Scan"}}
	}
	for name, one := range map[string]struct {
		held heldScopes
		want []apiserver.HealthCheck
	}{
		"nothing": {heldScopes{}, nil},
		"two tasks": {heldScopes{"rss": late, "hunt": early}, []apiserver.HealthCheck{{
			ID: "paused_tasks", Severity: apiserver.HealthWarning, Link: "/settings/scheduler", Dismissible: true,
			Message: "Search, RSS sync are paused: by hand on 1 Dec 08:00 UTC. Resume them in the scheduler.",
		}}},
		"everything": {heldScopes{jobs.AllTasks: early, "rss": late}, []apiserver.HealthCheck{{
			ID: "paused_all_tasks", Severity: apiserver.HealthWarning, Link: "/settings/scheduler", Dismissible: true,
			Message: "All scheduled tasks are paused: by hand on 1 Dec 08:00 UTC. They resume when you resume them.",
		}}},
	} {
		got := SystemHealth{Pauses: one.held, Tasks: tasks}.pausedTasks()
		if !slices.Equal(got, one.want) {
			t.Errorf("%s: %+v, want %+v", name, got, one.want)
		}
	}
}

func TestFullQueues_WarnOnlyWhereTheLimitIsReached(t *testing.T) {
	health := SystemHealth{Queued: func(_ context.Context, id int64) (int, error) { return int(id), nil }}
	got := health.fullQueues(t.Context(), []settings.Downloader{
		{ID: settings.DefaultMaxQueued, Name: "Full", Enabled: true},
		{ID: settings.DefaultMaxQueued - 1, Name: "Room", Enabled: true},
		{ID: settings.DefaultMaxQueued + 1, Name: "Off"},
	})
	want := []apiserver.HealthCheck{{
		ID: "full_queue_10", Severity: apiserver.HealthWarning, Link: "/connections/downloaders", Dismissible: true,
		Message: "Automatic sends to Full are paused: 10 of Solarr's downloads are in its queue (limit 10). " +
			"They resume when it holds fewer than 10; releases found meanwhile wait.",
	}}
	if !slices.Equal(got, want) {
		t.Errorf("checks = %+v, want %+v", got, want)
	}
}

func TestPausedByMode_NamesSafeModeAndTheSolarrMode(t *testing.T) {
	ids := func(checks []apiserver.HealthCheck) []string {
		var out []string
		for _, check := range checks {
			out = append(out, check.ID)
		}
		return out
	}
	if got := ids(pausedByMode(true, &settings.Snapshot{})); !slices.Equal(got, []string{"paused_safe_mode"}) {
		t.Errorf("safe mode: %v", got)
	}
	if got := ids(pausedByMode(false, &settings.Snapshot{})); got != nil {
		t.Errorf("normal: %v", got)
	}
}

func TestPausedNodeWork_OnlyWhereNoNodeTakesItAndOneWouldIfSwitchedOn(t *testing.T) {
	does := map[string]bool{"transcode": true, "probe": true}
	rows := []settings.Node{
		{ID: 1, Builtin: true, State: settings.NodeEnabled, Groups: map[string]bool{"probe": true}},
		{ID: 2, Name: "Cellar", State: settings.NodeDisabled, Groups: does},
		{ID: 3, Name: "New", State: settings.NodePending, Groups: map[string]bool{"scan": true}},
	}
	states := []nodes.NodeState{
		{ID: 1, Enabled: true, Groups: map[nodes.Group]bool{nodes.GroupProbe: true}},
		{ID: 2, Groups: map[nodes.Group]bool{nodes.GroupProbe: true, nodes.GroupTranscode: true}},
	}
	got := pausedNodeWork(rows, states, map[nodes.Group]int{nodes.GroupTranscode: 2})
	want := []apiserver.HealthCheck{{
		ID: "paused_nodes_transcode", Severity: apiserver.HealthWarning, Link: "/nodes", Dismissible: true,
		Message: "Converting is paused: every node that does it is switched off or paused (Cellar), with 2 waiting. " +
			"It resumes when one of them is switched on or resumed.",
	}}
	if !slices.Equal(got, want) {
		t.Errorf("checks = %+v, want %+v", got, want)
	}
}

func TestSwitchedOffPeers_WarnOnlyWithFilesStillToCome(t *testing.T) {
	health := SystemHealth{PeerFetches: func(_ context.Context, id int64) (int64, error) { return map[int64]int64{1: 3, 3: 5}[id], nil }}
	got := health.switchedOffPeers(t.Context(), []settings.Peer{
		{ID: 1, Name: "Attic", State: settings.PeerDisabled}, {ID: 2, Name: "Idle", State: settings.PeerDisabled}, {ID: 3, Name: "Live", State: settings.PeerActive},
	})
	want := []apiserver.HealthCheck{{
		ID: "paused_peer_1", Severity: apiserver.HealthWarning, Link: "/nodes", Dismissible: true,
		Message: "Fetching from Attic is paused: that paired instance is switched off, with 3 files still to come. " +
			"It resumes when you switch it on again.",
	}}
	if !slices.Equal(got, want) {
		t.Errorf("checks = %+v, want %+v", got, want)
	}
}

// The hunt is held only when no enabled client takes another automatic send.
func TestAllQueuesFull_OneClientWithRoomKeepsSearching(t *testing.T) {
	queued := func(_ context.Context, id int64) (int, error) { return int(id), nil }
	full := settings.Downloader{ID: settings.DefaultMaxQueued, Enabled: true}
	room := settings.Downloader{ID: settings.DefaultMaxQueued - 1, Enabled: true}
	off := settings.Downloader{ID: 1}
	for name, one := range map[string]struct {
		downloaders []settings.Downloader
		want        bool
	}{
		"no client":                 {nil, false},
		"none switched on":          {[]settings.Downloader{off}, false},
		"the one client is full":    {[]settings.Downloader{full, off}, true},
		"another still has room":    {[]settings.Downloader{full, room}, false},
		"the full one comes second": {[]settings.Downloader{room, full}, false},
	} {
		got, err := AllQueuesFull(t.Context(), one.downloaders, queued)
		if err != nil || got != one.want {
			t.Errorf("%s: %t, %v, want %t", name, got, err, one.want)
		}
	}
}
