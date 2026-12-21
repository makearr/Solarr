package model_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func TestLeadRuleRivals(t *testing.T) {
	reading := func(fit float64, precedence model.Precedence) model.Identification {
		return model.Identification{Precedence: precedence, Fit: &model.Fit{Score: fit, Work: "same|2001"}}
	}
	for name, tc := range map[string]struct {
		rival model.Identification
		want  bool
	}{
		// The same work name in another type is another work.
		"far behind":                    {reading(0.5, model.PrecedenceSearched), true},
		"close":                         {reading(0.9, model.PrecedenceSearched), false},
		"asserted where ours was found": {reading(0.1, model.PrecedenceAsserted), false},
	} {
		rule := model.LeadRule{On: true, Rivals: []model.Identification{tc.rival}}
		if _, got := rule.Pick([]model.Identification{reading(0.95, model.PrecedenceSearched)}); got != tc.want {
			t.Errorf("%s: picked = %v, want %v", name, got, tc.want)
		}
	}
}
