package model_test

import (
	"context"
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

// Music's candidates carry no fit: their own confidence, precedence and evidence speak.
func TestLeadRulePickByEvidence(t *testing.T) {
	heard := func(id string, confidence float64, precedence model.Precedence, facts ...string) model.Identification {
		one := model.Identification{ExternalID: &model.ExternalID{ExternalID: id}, Confidence: confidence, Precedence: precedence}
		for i := 0; i+1 < len(facts); i += 2 {
			one.Evidence = append(one.Evidence, model.MatchEvidence{Kind: facts[i], Detail: facts[i+1]})
		}
		return one
	}
	searched, asserted := model.PrecedenceSearched, model.PrecedenceAsserted
	far := heard("2", 0.5, searched, "title", "Other", "artist", "Vale")
	for name, test := range map[string]struct {
		candidates []model.Identification
		placed     bool
	}{
		"clearly ahead":          {[]model.Identification{heard("1", 0.85, searched, "title", "Tide", "artist", "Vale"), far}, true},
		"an assertion behind":    {[]model.Identification{heard("1", 0.85, searched), heard("2", 0.5, asserted)}, false},
		"contradicted":           {[]model.Identification{heard("1", 0.85, searched, "contradicted", "true"), far}, false},
		"not accepted":           {[]model.Identification{heard("1", 0.85, searched, "accepted", "false"), far}, false},
		"the same release twice": {[]model.Identification{heard("1", 0.85, searched, "title", "Tide", "artist", "Vale"), heard("2", 0.5, searched, "title", "tide", "artist", "vale")}, false},
	} {
		if _, placed := (model.LeadRule{Threshold: 0.9}).Pick(test.candidates); placed != test.placed {
			t.Errorf("%s: placed = %t, want %t", name, placed, test.placed)
		}
	}
}

// The chain places the clear leader and keeps its evidence on the candidate.
func TestRunChainPlacesTheClearLeader(t *testing.T) {
	found := []model.Identification{
		{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "1"}, Confidence: 0.85, Precedence: model.PrecedenceSearched},
		{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "2"}, Confidence: 0.6, Precedence: model.PrecedenceSearched},
	}
	config := model.ChainConfig{AcceptThreshold: 0.9, AmbiguityThreshold: 0.9}
	for _, rule := range []model.LeadRule{{}, {Threshold: 0.9}} {
		config.Lead = rule
		result, err := model.RunChain(t.Context(), []model.Identifier{answering(found)}, model.FileRef{RelPath: "a"}, config)
		if err != nil {
			t.Fatal(err)
		}
		placed := result.Best != nil && result.Best.ExternalID.ExternalID == "1" && len(result.Best.Evidence) == 1
		if placed != (rule.Threshold != 0) {
			t.Errorf("rule %+v: best = %+v", rule, result.Best)
		}
	}
}

type answering []model.Identification

func (answering) Name() string { return "answering" }
func (answering) Order() int   { return 1 }
func (a answering) Identify(context.Context, model.FileRef) ([]model.Identification, error) {
	return append([]model.Identification(nil), a...), nil
}
