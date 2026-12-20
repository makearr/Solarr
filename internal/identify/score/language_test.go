package score

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func TestEvaluateLanguage_EmptyPolicyMeansNoConstraint(t *testing.T) {
	gates, components := EvaluateLanguage(LanguagePolicy{}, nil, nil)
	if len(gates) != 0 || len(components) != 0 {
		t.Errorf("gates=%v components=%v, want both empty for an empty policy", gates, components)
	}
}

func TestEvaluateLanguage_AnyOfSemantics(t *testing.T) {
	policy := LanguagePolicy{AudioRequired: []string{"en", "de"}}

	gates, _ := EvaluateLanguage(policy, []string{"en"}, nil)
	if len(gates) != 1 || !gates[0].Passed {
		t.Errorf("English-only audio against require [en de]: gates=%+v, want one passing gate", gates)
	}

	gates, _ = EvaluateLanguage(policy, []string{"de"}, nil)
	if len(gates) != 1 || !gates[0].Passed {
		t.Errorf("German-only audio against require [en de]: gates=%+v, want one passing gate", gates)
	}

	gates, _ = EvaluateLanguage(policy, []string{"ru"}, nil)
	if len(gates) != 1 || gates[0].Passed {
		t.Errorf("Russian-only audio against require [en de]: gates=%+v, want one failing gate", gates)
	}
}

func TestEvaluateLanguage_UnmeasuredMarksTheGateDistinctly(t *testing.T) {
	gates, _ := EvaluateLanguage(LanguagePolicy{AudioRequired: []string{"en"}}, nil, nil)
	if len(gates) != 1 || gates[0].Got != unmeasuredFact {
		t.Errorf("gates = %+v, want one gate with Got=%q", gates, unmeasuredFact)
	}
}

func TestEvaluateLanguage_PreferredContributesASmallBonusPerLanguage(t *testing.T) {
	policy := LanguagePolicy{AudioPreferred: []string{"en", "ja"}}
	_, components := EvaluateLanguage(policy, []string{"en"}, nil)
	if len(components) != 1 || components[0].Delta != languagePreferenceBonus {
		t.Errorf("components = %+v, want exactly one component of delta %v", components, languagePreferenceBonus)
	}
}

func TestEvaluateWithLanguage_LanguageRejectionOverridesQualityAccept(t *testing.T) {
	profile := Profile{}
	facts := Facts{}
	policy := LanguagePolicy{AudioRequired: []string{"en"}}

	decision := EvaluateWithLanguage(profile, facts, nil, policy, []string{"ru"}, nil)
	if decision.Outcome != model.OutcomeReject {
		t.Errorf("Outcome = %v, want REJECT", decision.Outcome)
	}
	if len(decision.Rejections) != 1 {
		t.Errorf("Rejections = %v, want exactly one", decision.Rejections)
	}
}

func TestEvaluateWithLanguage_UnmeasuredLanguageDefersAnAcceptedQualityDecision(t *testing.T) {
	profile := Profile{}
	facts := Facts{}
	policy := LanguagePolicy{AudioRequired: []string{"en"}}

	decision := EvaluateWithLanguage(profile, facts, nil, policy, nil, nil)
	if decision.Outcome != model.OutcomeDefer {
		t.Errorf("Outcome = %v, want DEFER (audio track data simply hasn't been probed)", decision.Outcome)
	}
	if len(decision.Deferrals) != 1 {
		t.Errorf("Deferrals = %v, want exactly one", decision.Deferrals)
	}
}

func TestEvaluateWithLanguage_QualityRejectionSurvivesAPassingLanguageGate(t *testing.T) {
	profile := Profile{Require: Requirements{RejectCodecs: []string{"xvid"}}}
	facts := Facts{File: FileFacts{VideoCodec: "xvid"}}
	policy := LanguagePolicy{AudioRequired: []string{"en"}}

	decision := EvaluateWithLanguage(profile, facts, nil, policy, []string{"en"}, nil)
	if decision.Outcome != model.OutcomeReject {
		t.Errorf("Outcome = %v, want REJECT (quality's own gate failed)", decision.Outcome)
	}
}

func TestEvaluateWithLanguage_RejectDubbedRefusesAReleaseThatNamesNoOriginalAudio(t *testing.T) {
	policy := LanguagePolicy{RejectDubbed: true, OriginalLanguage: "ja"}
	refused := EvaluateWithLanguage(Profile{}, Facts{}, nil, policy, []string{"de"}, nil)
	want := model.Decision{
		Outcome: model.OutcomeReject,
		Gates:   []model.GateResult{{Gate: "original_audio", Passed: false, Wanted: "original audio (ja)", Got: "de"}},
		Rejections: []model.Rejection{{
			Rule: "original_audio", Field: "original_audio", Wanted: "original audio (ja)", Got: "de",
		}},
	}
	if !reflect.DeepEqual(stripQuality(refused), want) {
		t.Errorf("a German dub of a Japanese work = %+v, want %+v", stripQuality(refused), want)
	}
	for name, present := range map[string][]string{"the original among the languages": {"de", "ja"}, "the release claims the original": {"orig"}, "no language named": nil} {
		if decision := EvaluateWithLanguage(Profile{}, Facts{}, nil, policy, present, nil); decision.Outcome != model.OutcomeAccept {
			t.Errorf("%s: outcome = %v, want ACCEPT", name, decision.Outcome)
		}
	}
	if decision := EvaluateWithLanguage(Profile{}, Facts{}, nil, LanguagePolicy{RejectDubbed: true}, []string{"de"}, nil); decision.Outcome != model.OutcomeAccept {
		t.Errorf("a work with no known original language refuses nothing: %v", decision.Outcome)
	}
}

func TestEvaluateWithLanguage_PreferOriginalAudioAddsAComponentOnlyWhenTheOriginalIsHeard(t *testing.T) {
	policy := LanguagePolicy{PreferOriginalAudio: true, OriginalLanguage: "ja"}
	heard := EvaluateWithLanguage(Profile{}, Facts{}, nil, policy, []string{"ja", "en"}, nil)
	wantComponent := model.ScoreComponent{Rule: "preferred-original-audio", Label: "Original audio language: ja", Delta: languagePreferenceBonus}
	if heard.Outcome != model.OutcomeAccept || !reflect.DeepEqual(heard.Components, []model.ScoreComponent{wantComponent}) {
		t.Errorf("original heard = %v %+v, want ACCEPT with %+v", heard.Outcome, heard.Components, wantComponent)
	}
	if dubbed := EvaluateWithLanguage(Profile{}, Facts{}, nil, policy, []string{"en"}, nil); dubbed.Outcome != model.OutcomeAccept || len(dubbed.Components) != 0 {
		t.Errorf("a dub = %v %+v, want ACCEPT and no bonus: preferring never refuses", dubbed.Outcome, dubbed.Components)
	}
	if unknown := EvaluateWithLanguage(Profile{}, Facts{}, nil, LanguagePolicy{PreferOriginalAudio: true}, []string{"ja"}, nil); len(unknown.Components) != 0 {
		t.Errorf("no known original language: %+v, want no component", unknown.Components)
	}
}

// stripQuality drops what the quality half of a decision always carries, so a test names only the language part.
func stripQuality(decision model.Decision) model.Decision {
	decision.Quality, decision.Components = model.QualityVector{}, nil
	return decision
}
