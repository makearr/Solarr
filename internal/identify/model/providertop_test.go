package model_test

import (
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func TestByFit_TheProvidersFirstHitStaysAmongTheFirst(t *testing.T) {
	var list []model.Identification
	for i, score := range []float64{0.02, 0.45, 0.44, 0.43, 0.4} {
		list = append(list, model.Identification{Strategy: strconv.Itoa(i), ProviderTop: i == 0, Fit: &model.Fit{Score: score}})
	}
	order := func(candidates []model.Identification) (out string) {
		for _, c := range candidates {
			out += c.Strategy
		}
		return out
	}
	if got := order(model.ByFit(list)); got != "12034" {
		t.Errorf("ByFit = %s, want 12034", got)
	}
	rivals := []model.Identification{{Strategy: "r", Confidence: 0.5, Evidence: []model.MatchEvidence{{Kind: model.EvidenceOtherType, Detail: "movie"}}}}
	if got := order(model.RankReadings(model.ByFit(list), rivals)); got != "r10234" && got != "r12034" {
		t.Errorf("RankReadings = %s, want the first hit among the first three", got)
	}
}
