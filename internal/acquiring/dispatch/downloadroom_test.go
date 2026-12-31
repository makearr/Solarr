package dispatch_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func newTestLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatal(err)
	}
	return opened
}

func TestHeadroomFor_TheDownloadDriveHoldsAGrabItHasNoRoomFor(t *testing.T) {
	opened := newTestLibrary(t)
	cases := []struct {
		name            string
		origin          dispatch.GrabOrigin
		library         int64
		measured, known bool
		download        int64
		want            dispatch.Headroom
	}{
		{"tighter drive", dispatch.GrabRSS, 100, true, true, 40, dispatch.Headroom{Bytes: 40, Gated: true}},
		{"tighter library", dispatch.GrabRSS, 30, true, true, 40, dispatch.Headroom{Bytes: 30, Gated: true}},
		{"library unknown", dispatch.GrabRSS, 0, false, true, 40, dispatch.Headroom{Bytes: 40, Gated: true}},
		{"drive unknown", dispatch.GrabRSS, 100, true, false, 0, dispatch.Headroom{Bytes: 100, Gated: true}},
		{"neither", dispatch.GrabRSS, 0, false, false, 0, dispatch.Headroom{}},
		{"a person's own grab", dispatch.GrabUser, 100, true, true, 1, dispatch.Headroom{}},
	}
	for _, each := range cases {
		d := dispatch.Dispatch{
			Acquisitions: library.NewAcquisitions(opened),
			DownloadRoom: func(context.Context) (int64, bool) { return each.download, each.known },
		}
		got, err := d.HeadroomFor(t.Context(), 1, each.origin, each.library, each.measured)
		if err != nil || got != each.want {
			t.Errorf("%s: %+v, %v; want %+v", each.name, got, err, each.want)
		}
	}
}
