package model_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func candidate(id string, score float64, contradiction, work string) model.Identification {
	return model.Identification{
		ExternalID: &model.ExternalID{Provider: "p", ExternalID: id}, Confidence: 0.6,
		Fit: &model.Fit{Score: score, Contradiction: contradiction, Work: work},
	}
}

func TestLeadRulePick(t *testing.T) {
	rule := model.LeadRule{Threshold: 0.9}
	far := candidate("2", 0.4, "", "other")
	for name, test := range map[string]struct {
		rule       model.LeadRule
		candidates []model.Identification
		placed     string
	}{
		"clearly ahead":                 {rule, []model.Identification{far, candidate("1", 0.8, "", "a")}, "1"},
		"exactly the margin below":      {rule, []model.Identification{candidate("1", 0.85, "", "a"), candidate("2", 0.7, "", "b")}, "1"},
		"under the margin":              {rule, []model.Identification{candidate("1", 0.85, "", "a"), candidate("2", 0.71, "", "b")}, ""},
		"under the floor":               {rule, []model.Identification{candidate("1", 0.74, "", "a"), far}, ""},
		"on the floor":                  {rule, []model.Identification{candidate("1", 0.75, "", "a"), far}, "1"},
		"reaching the threshold":        {rule, []model.Identification{candidate("1", 0.9, "", "a"), far}, ""},
		"alone":                         {rule, []model.Identification{candidate("1", 0.8, "", "a")}, ""},
		"alone though listed twice":     {rule, []model.Identification{candidate("1", 0.8, "", "a"), candidate("1", 0.8, "", "a")}, ""},
		"listed twice beside another":   {rule, []model.Identification{candidate("1", 0.8, "", "a"), candidate("1", 0.8, "", "a"), far}, "1"},
		"contradicted":                  {rule, []model.Identification{candidate("1", 0.8, "year", "a"), far}, ""},
		"one work under two ids":        {rule, []model.Identification{candidate("1", 0.8, "", "a"), candidate("2", 0.4, "", "a")}, ""},
		"switched off":                  {model.LeadRule{}, []model.Identification{candidate("1", 0.8, "", "a"), far}, ""},
		"an unscored one by confidence": {rule, []model.Identification{{ExternalID: &model.ExternalID{ExternalID: "1"}, Confidence: 0.8}, {ExternalID: &model.ExternalID{ExternalID: "2"}, Confidence: 0.6}}, "1"},
		"nothing":                       {rule, nil, ""},
	} {
		pick, ok := test.rule.Pick(test.candidates)
		placed := ""
		if ok {
			placed = pick.ExternalID.ExternalID
		}
		if placed != test.placed {
			t.Errorf("%s: placed %q, want %q", name, placed, test.placed)
		}
	}
	pick, _ := rule.Pick([]model.Identification{candidate("1", 0.8, "", "a"), far})
	got := [3]string{pick.Evidence[0].Kind, pick.Evidence[0].Detail, ""}
	if want := [3]string{model.EvidenceClearLead, "0.80 0.40", ""}; got != want || pick.Confidence != 0.8 {
		t.Errorf("evidence = %v at %v, want %v at 0.8", got, pick.Confidence, want)
	}
}
