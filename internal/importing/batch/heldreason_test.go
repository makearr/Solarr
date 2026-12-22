package batch_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
)

// A unit with suggestions never says that nothing was found.
func TestHeldReason(t *testing.T) {
	fit := func(score float64) model.Identification { return model.Identification{Fit: &model.Fit{Score: score}} }
	for name, c := range map[string]struct {
		candidates []model.Identification
		want       string
	}{
		"nothing":         {want: "none found"},
		"one":             {[]model.Identification{fit(0.8)}, "no suggestion is sure enough"},
		"two apart":       {[]model.Identification{fit(0.8), fit(0.7)}, "no suggestion is sure enough"},
		"two equal":       {[]model.Identification{fit(0.8), fit(0.8)}, "several suggestions fit equally well"},
		"two without fit": {[]model.Identification{{}, {}}, "no suggestion is sure enough"},
	} {
		if got := batch.HeldReason(c.candidates, "none found"); got != c.want {
			t.Errorf("%s = %q, want %q", name, got, c.want)
		}
	}
}
