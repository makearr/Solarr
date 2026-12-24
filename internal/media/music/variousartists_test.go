package music_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

const variousArtists = "89ad4ac3-39f7-470e-963a-56509c546377"

func TestAdder_VariousArtistsIsNeverFollowed(t *testing.T) {
	adder, _, people, _ := newAdder(t, &fakeSource{})
	_, err := adder.AddWork(t.Context(), media.AddRequest{
		CategoryID: addLibraryID, Kind: music.AddKindArtist, Provider: music.ProviderArtist, ExternalID: variousArtists, Monitored: true,
	})
	if !errors.Is(err, music.ErrNoDiscography) {
		t.Errorf("err = %v, want music.ErrNoDiscography", err)
	}
	if _, found, err := people.FindByExternalID(t.Context(), music.ProviderArtist, variousArtists); err != nil || found {
		t.Errorf("a person was made: %v, %v", found, err)
	}
}

// compilationArtist is lidarrAnswers whose monitored artist is Various Artists.
type compilationArtist struct{}

func (compilationArtist) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := lidarrAnswers{}.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(response.Body)
	response.Body = io.NopCloser(strings.NewReader(strings.Replace(string(body), addedArtistMBID, variousArtists, 1)))
	return response, err
}

func TestLidarrImport_AMonitoredVariousArtistsIsNotFollowed(t *testing.T) {
	opened, identity, _, _, fake := newResolveFixture(t, &refusingSource{})
	importer := music.LidarrImport{
		Categories: fakeCategories{addLibraryID: settings.Category{ID: addLibraryID, MediaType: string(music.MediaType)}},
		Identity:   identity, People: library.NewPeople(opened), Desired: library.NewDesired(opened), DefaultProfileID: 1, Clock: fake,
	}
	wall := clock.NewFakeAtEpoch()
	client := httpx.NewClient(wall, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(wall, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(wall, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "lidarr-test", UserAgent: "test", Transport: compilationArtist{}})
	var recorded []library.NewArrImportItem
	if _, err := importer.Import(t.Context(), arrmap.Run{
		Client:   arrimport.NewLidarrClient(client, "http://lidarr.local", "key"),
		Options:  arrmap.Options{Monitored: true, Albums: "all"},
		Place:    func(string) (int64, bool) { return addLibraryID, true },
		Progress: func(int64, int64) {},
		Record: func(_ context.Context, item library.NewArrImportItem) error {
			recorded = append(recorded, item)
			return nil
		},
		Link: func(context.Context, string, int64, string, int64) {},
	}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(recorded) == 0 || recorded[0].SubscriptionID != nil {
		t.Errorf("recorded = %+v, want the artist without a follow", recorded)
	}
}
