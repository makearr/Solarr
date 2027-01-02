package review

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media"
)

// refusingPlacer records what it was asked to place and answers that no source is there.
type refusingPlacer struct{ asked *media.Placement }

func (p refusingPlacer) PlaceFile(_ context.Context, _, _ int64, placement media.Placement, _ bool) (int64, int64, error) {
	*p.asked = placement
	return 0, 0, media.ErrSourceUnavailable
}

func TestResolveUnidentified_HandsOverWhatThePickedSuggestionSaid(t *testing.T) {
	env := newMoveEnv(t)
	shown := model.ExternalID{Title: "The Lantern Keeper by Mara Quell", Date: "1987"}
	if err := env.queued.Record(t.Context(), []library.QueueEntry{{MediaObjectID: env.object, RootFolderID: env.sourceRoot, RelPath: "Zanu/ep.mkv", At: 2,
		Candidates: []model.Identification{{Strategy: "parse", ExternalID: &model.ExternalID{Provider: "isbn", ExternalID: "9780000000019"}, Evidence: shown.Evidence()}}}}); err != nil {
		t.Fatal(err)
	}
	var asked media.Placement
	env.resolver.PlacingFiles = func(string) (media.PlacingFiles, bool) { return refusingPlacer{&asked}, true }

	for id, want := range map[string]model.Seen{"9780000000019": {Title: shown.Title, Date: shown.Date}, "9780000000026": {}} {
		_, _, err := env.resolver.ResolveUnidentified(t.Context(), env.object, nil, apiserver.FilePlacement{Provider: "isbn", ExternalID: id}, false)
		if !errors.Is(err, apiserver.ErrSeriesSourceUnavailable) {
			t.Errorf("%s: err = %v, want the sources unavailable", id, err)
		}
		if asked.Seen != want {
			t.Errorf("%s: seen %+v, want %+v", id, asked.Seen, want)
		}
	}
}
