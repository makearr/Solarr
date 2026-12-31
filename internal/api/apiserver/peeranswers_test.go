package apiserver_test

import (
	"context"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

// keptPages hands out two entries after the start and nothing after them.
func keptPages(_ context.Context, after instancelink.AnswerPlace) ([]instancelink.KeptAnswer, error) {
	at := time.Unix(1_700_000_000, 0).UTC()
	entry := func(id string) instancelink.KeptAnswer {
		return instancelink.KeptAnswer{Kind: "work", ID: id, CachedAnswer: instancelink.CachedAnswer{Source: "example", Body: "{}", FetchedAt: at}}
	}
	if after.ID == "b" {
		return nil, nil
	}
	return []instancelink.KeptAnswer{entry("a"), entry("b")}, nil
}

// The kept answers name everything looked up there, so only an administrator's key is handed them.
func TestPeerAnswersNeedAnAdministratorsKey(t *testing.T) {
	for _, admin := range []bool{true, false} {
		t.Run(strconv.FormatBool(admin), func(t *testing.T) {
			var taken []string
			here := newInstance(t, "here", func(paired *federation.Config, _ *apiserver.Config) {
				paired.Keep = func(_ context.Context, page []instancelink.KeptAnswer) error {
					for _, one := range page {
						taken = append(taken, one.ID)
					}
					return nil
				}
			})
			// One clock on both sides, or the answers' ages would mean nothing and they are not taken.
			there := newInstance(t, "there", func(paired *federation.Config, served *apiserver.Config) {
				paired.Kept, served.Clock = keptPages, clock.NewSystem()
			})
			owner := there.housemate.ID
			if admin {
				owner = there.admin.ID
			}
			key, hash, err := auth.GenerateAPIKey()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := there.cache.CreateAPIKey(t.Context(), clock.NewSystem(), settings.NewAPIKey{
				UserID: owner, Name: "peer", Hash: hash, Key: key, Purpose: settings.KeyFederation,
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := here.service.Add(t.Context(), there.url, key, here.url, here.admin.ID); err != nil {
				t.Fatal(err)
			}
			if err := there.service.Approve(t.Context(), there.peer(t).ID); err != nil {
				t.Fatal(err)
			}
			// One round learns of the approval, the next greets.
			for range 2 {
				here.service.Presence(t.Context())
			}
			for range 2 {
				if err := here.service.Exchange(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			var want []string
			if admin {
				want = []string{"a", "b"}
			}
			if !reflect.DeepEqual(taken, want) {
				t.Errorf("taken %v, want %v", taken, want)
			}
		})
	}
}
