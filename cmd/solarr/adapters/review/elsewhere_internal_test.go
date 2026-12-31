package review

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/media"
)

type placer struct {
	asked *[]media.Placement
	takes string
}

func (p placer) PlaceFile(_ context.Context, _, _ int64, placement media.Placement, _ bool) (int64, int64, error) {
	*p.asked = append(*p.asked, placement)
	// The first source answers without a failure and without placing anything.
	if placement.ExternalID == "1" {
		return 0, 0, nil
	}
	if placement.ExternalID != p.takes {
		return 0, 0, media.ErrInvalidAdd
	}
	return 0, 1, nil
}

func TestPlaceElsewhere_TriesEachIDUntilOneIsTaken(t *testing.T) {
	env := newMoveEnv(t)
	var asked []media.Placement
	env.resolver.Identity = library.NewIdentity(env.store)
	env.resolver.PlacingFiles = func(string) (media.PlacingFiles, bool) { return placer{asked: &asked, takes: "2"}, true }
	ids := []findings.ID{{Provider: "a", ExternalID: "1"}, {Provider: "b", ExternalID: "2"}, {Provider: "c", ExternalID: "3"}}
	if err := env.resolver.PlaceElsewhere(t.Context(), env.sourceRoot, env.object, ids); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[1].Provider != "b" {
		t.Errorf("asked = %+v", asked)
	}
	if err := env.resolver.PlaceElsewhere(t.Context(), env.sourceRoot, env.object, ids[:1]); err == nil {
		t.Error("a file nothing places reports no failure")
	}
	if _, err := env.queued.Get(t.Context(), env.object); err != nil {
		t.Errorf("a file nothing places left the queue: %v", err)
	}
}
