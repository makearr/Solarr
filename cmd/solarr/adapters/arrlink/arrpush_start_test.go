package arrlink

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// gatedArr holds every answer back until the gate opens.
type gatedArr struct {
	gate  chan struct{}
	inner http.RoundTripper
}

func (g gatedArr) RoundTrip(request *http.Request) (*http.Response, error) {
	<-g.gate
	return g.inner.RoundTrip(request)
}

// A send runs apart from the request, one at a time per connection, and the connection keeps what it did.
func TestStartPush_RunsOnceAndRecordsItsResult(t *testing.T) {
	cache := newSetupCache(t)
	cipher, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	if err := cache.SetSolarrMode(t.Context(), clock.NewFakeAtEpoch(), settings.ModeArrCompanion); err != nil {
		t.Fatal(err)
	}
	instance, err := cache.CreateArrInstance(t.Context(), settings.ArrInstanceRequest{App: settings.ArrAppReadarr, Name: "R", BaseURL: "http://readarr.local", Enabled: true, PushMonitoring: true}, secrets.Secret("k"), 1)
	if err != nil {
		t.Fatal(err)
	}
	opened := adaptertest.NewLibrary(t)
	arr := gatedArr{gate: make(chan struct{}), inner: &scriptedArr{answers: map[string]string{"/api/v1/system/status": `{}`}}}
	sync := ArrSync{Cache: cache, Links: library.NewArrLinks(opened), Progress: NewArrProgress(), Clock: clock.NewFakeAtEpoch(),
		Importers: map[settings.ArrApp]arrmap.Importer{settings.ArrAppReadarr: nil},
		Lidarr:    func(string, string) arrimport.LidarrClient { return lidarrOver(arr) }}
	if err := sync.StartPush(t.Context(), instance.ID); err != nil {
		t.Fatal(err)
	}
	if err := sync.StartPush(t.Context(), instance.ID); !errors.Is(err, apiserver.ErrArrSyncAlreadyRunning) || !sync.Pushing(instance.ID) {
		t.Fatalf("a second send = %v, pushing %t", err, sync.Pushing(instance.ID))
	}
	close(arr.gate)
	for deadline := time.After(10 * time.Second); sync.Pushing(instance.ID); {
		select {
		case <-deadline:
			t.Fatal("the send never ended")
		case <-time.After(10 * time.Millisecond):
		}
	}
	stored, err := cache.GetArrInstance(t.Context(), instance.ID)
	if err != nil || stored.LastPush == nil || stored.LastPushedAt == nil || stored.LastPush.Error != "" {
		t.Fatalf("recorded %+v, %v", stored.LastPush, err)
	}
}
