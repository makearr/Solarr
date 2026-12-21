package importjob

import (
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
)

// Confirming a guess never takes the library's own weaker one while another type reads the files better.
func TestTopCandidate_RefusesAUnitAnotherTypeReadsBest(t *testing.T) {
	own := model.Identification{Strategy: "parse", ExternalID: &model.ExternalID{Provider: "tmdb", ExternalID: "1"}, Confidence: 0.6}
	other := model.Identification{Strategy: model.EvidenceOtherType, Confidence: 0.9, Evidence: []model.MatchEvidence{{Kind: model.EvidenceOtherType, Detail: "tv"}}}
	unit := func(candidates ...model.Identification) library.Unit {
		return library.Unit{ID: 1, CandidatesJSON: library.CandidatesJSON(candidates)}
	}
	if _, err := topCandidate(unit(other, own)); !errors.Is(err, ErrNoCandidate) {
		t.Errorf("other type first: err = %v, want no candidate", err)
	}
	got, err := topCandidate(unit(own, other))
	if err != nil || got.ExternalID == nil || got.ExternalID.ExternalID != "1" {
		t.Errorf("own first: candidate = %+v, %v", got, err)
	}
}
