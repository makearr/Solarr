package importjob_test

import (
	"context"

	"github.com/makearr/Solarr/internal/importing/batch"
)

// These fakes match nothing: the name stage is tested with its own importer.
func (*fittingImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return make([]batch.UnitMatch, len(request.Units))
}

func (*recordingImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return make([]batch.UnitMatch, len(request.Units))
}

func (*heldImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return make([]batch.UnitMatch, len(request.Units))
}

func (*packingImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return make([]batch.UnitMatch, len(request.Units))
}

func (*heldRecorder) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	return make([]batch.UnitMatch, len(request.Units))
}
