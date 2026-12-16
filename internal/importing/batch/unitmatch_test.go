package batch_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
)

func TestUnitMatchMatchedNeedsASureWorkOrProviderID(t *testing.T) {
	for _, c := range []struct {
		name  string
		match batch.UnitMatch
		want  bool
	}{
		{"a work of the library", batch.UnitMatch{WorkID: 7, Confidence: 1}, true},
		{"a provider id", batch.UnitMatch{External: &model.ExternalID{Provider: "p", ExternalID: "1"}, Confidence: 0.95}, true},
		{"too unsure", batch.UnitMatch{WorkID: 7, Confidence: 0.5}, false},
		{"an excluded work is no match", batch.UnitMatch{WorkID: batch.Excluded, Confidence: 1}, false},
		{"nothing", batch.UnitMatch{Confidence: 1}, false},
	} {
		if got := c.match.Matched(); got != c.want {
			t.Errorf("%s: Matched() = %v, want %v", c.name, got, c.want)
		}
	}
}
