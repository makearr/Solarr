package tv_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
)

// switchableOrderings is fakeOrderings that also lists the aired order, and can stop answering for the DVD one.
type switchableOrderings struct {
	fakeOrderings
	dvdDown *bool
}

func (o switchableOrderings) Episodes(ctx context.Context, id int64, order string) ([]tvdb.Episode, error) {
	if order == "official" {
		return []tvdb.Episode{
			{ID: 1, SeasonNumber: 0, Number: 1}, {ID: 2, SeasonNumber: 1, Number: 1}, {ID: 3, SeasonNumber: 1, Number: 2},
			{ID: 4, SeasonNumber: 2, Number: 1}, {ID: 5, SeasonNumber: 2, Number: 2}, {ID: 6, SeasonNumber: 2, Number: 3},
		}, nil
	}
	if o.dvdDown != nil && *o.dvdDown {
		return nil, errors.New("down")
	}
	return o.fakeOrderings.Episodes(ctx, id, order)
}

func storedOrders(t *testing.T, reader library.SeriesReader, workID int64) map[string]map[string]string {
	t.Helper()
	detail, err := reader.GetOf(t.Context(), tv.MediaType, 7, workID, addNow)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	for _, episode := range detail.Episodes {
		if episode.Orders != nil {
			out[episode.MediaRef] = episode.Orders
		}
	}
	return out
}

// Only the episodes another ordering places elsewhere are stored; switching the series stores the order it left, and an
// ordering that does not answer keeps what was stored.
func TestTheOtherOrderingsPlacesAreStoredWhereTheyDiffer(t *testing.T) {
	cache := settingsCache(t)
	service, opened := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	down := false
	service.Reader, service.Orderings = library.NewSeriesReader(opened), switchableOrderings{dvdDown: &down}
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 7, ProfileID: profileID(t, cache, "Any"), Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, profileID(t, cache, "Any"))
	dvd := func(ref string) map[string]string { return map[string]string{"tvdb:dvd": ref} }
	want := map[string]map[string]string{
		tv.MediaRef(1, 1): dvd(tv.MediaRef(1, 2)), tv.MediaRef(1, 2): dvd(tv.MediaRef(1, 1)), tv.MediaRef(2, 1): dvd(tv.MediaRef(1, 3)),
		tv.MediaRef(2, 2): dvd(tv.MediaRef(2, 1)), tv.MediaRef(2, 3): dvd(tv.MediaRef(2, 2)),
	}
	reader := library.NewSeriesReader(opened)
	if got := storedOrders(t, reader, added.WorkID); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored = %v\nwant %v", got, want)
	}
	refresh := tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 7, ProfileID: profileID(t, cache, "Any")}
	down = true
	if _, err := service.Refresh(t.Context(), refresh); err != nil {
		t.Fatal(err)
	}
	if got := storedOrders(t, reader, added.WorkID); !reflect.DeepEqual(got, want) {
		t.Errorf("after a refresh the DVD list did not answer: %v\nwant the stored %v", got, want)
	}
	down = false
	if _, err := service.ApplyNumbering(t.Context(), refresh, "tvdb:dvd"); err != nil {
		t.Fatal(err)
	}
	aired := func(ref string) map[string]string { return map[string]string{"tvdb:aired": ref} }
	switched := map[string]map[string]string{
		tv.MediaRef(1, 2): aired(tv.MediaRef(1, 1)), tv.MediaRef(1, 1): aired(tv.MediaRef(1, 2)), tv.MediaRef(1, 3): aired(tv.MediaRef(2, 1)),
		tv.MediaRef(2, 1): aired(tv.MediaRef(2, 2)), tv.MediaRef(2, 2): aired(tv.MediaRef(2, 3)),
	}
	if got := storedOrders(t, reader, added.WorkID); !reflect.DeepEqual(got, switched) {
		t.Errorf("numbered by DVD: %v\nwant %v", got, switched)
	}
}
