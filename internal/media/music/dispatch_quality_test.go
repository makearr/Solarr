package music_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/music"
)

func TestDispatch_TheProfileAReleaseFitsGoesWithItsDownload(t *testing.T) {
	for name, hold := range map[string]bool{"sent at once": false, "held and sent later": true} {
		t.Run(name, func(t *testing.T) {
			env := newSearchTestEnv(t)
			item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
			detail := env.recordDecision(t, item.ID, "ACCEPT")
			detail.Decision.ComponentsJSON = `[{"Rule":"profile-priority","ProfileID":42}]`
			client := music.DownloaderConn{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-1"}, Category: "music"}
			sender := env.dispatch([]music.DownloaderConn{client})
			ready := library.NewReadyQueue(env.library)
			sender.Ready = &ready
			if hold {
				if _, err := env.acquisitions.Create(t.Context(), library.NewAcquisition{DownloaderID: 5, DownloadClientRef: "other", Protocol: "usenet", State: "QUEUED", CreatedAt: 1, UpdatedAt: 1}); err != nil {
					t.Fatal(err)
				}
				client.MaxQueued = 1
				sender = env.dispatch([]music.DownloaderConn{client})
				sender.Ready = &ready
			}
			best, err := sender.SendBest(t.Context(), item.ID, []library.DecisionDetail{detail}, dispatch.Headroom{}, music.GrabAutomatic, env.clock.Now())
			if err != nil || best.Held != hold {
				t.Fatalf("best = %+v, %v", best, err)
			}
			if hold {
				free := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-2"}, Category: "music"}})
				free.Ready = &ready
				if sent, err := free.SendHeld(t.Context(), env.clock.Now()); err != nil || sent != 1 {
					t.Fatalf("sent = %d, %v", sent, err)
				}
			}
			active, err := env.acquisitions.ListActive(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var got int64
			for _, started := range active {
				if started.DesiredItemID != nil && *started.DesiredItemID == item.ID {
					if got, err = env.acquisitions.QualityProfileOf(t.Context(), started.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got != 42 {
				t.Errorf("quality = %d, want 42", got)
			}
		})
	}
}
