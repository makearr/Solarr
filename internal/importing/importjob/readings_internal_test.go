package importjob

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
)

func TestReadingsOf_AWeakGuessIsNoReading(t *testing.T) {
	candidate := func(score float64) model.Identification {
		return model.Identification{Fit: &model.Fit{Score: score, Title: "Harbour Singer"}}
	}
	got := readingsOf("tv", importbatch.UnitMatch{Candidates: []model.Identification{candidate(0.6), candidate(0.23)}})
	if len(got) != 1 || got[0].Confidence != 0.6 {
		t.Errorf("readings = %+v, want the one at 0.6", got)
	}
}
