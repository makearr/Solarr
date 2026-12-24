package score

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func float64Ptr(value float64) *float64 { return &value }
func stringPtr(value string) *string    { return &value }

func TestScoringRuleMatches_AllRequiredMustMatch(t *testing.T) {
	rule := ScoringRule{
		Specs: []Spec{
			{Field: "edition_tokens", Has: "remux", Required: true},
			{Field: "audio_codec", Eq: stringPtr("dts"), Required: true},
		},
	}
	facts := Facts{File: FileFacts{EditionTokens: []string{"remux"}, AudioCodec: "aac"}}
	if scoringRuleMatches(rule, facts, nil) {
		t.Error("scoringRuleMatches = true, want false (one required spec fails)")
	}
}

func TestScoringRuleMatches_NonRequiredIsAnyOf(t *testing.T) {
	rule := ScoringRule{
		Specs: []Spec{
			{Field: "seeders", GTE: float64Ptr(20)},
			{Field: "protocol", Eq: stringPtr("usenet")},
		},
	}
	facts := Facts{Release: ReleaseFacts{Seeders: 5, Protocol: "usenet"}}
	if !scoringRuleMatches(rule, facts, nil) {
		t.Error("scoringRuleMatches = false, want true (one of two non-required specs matches)")
	}
}

func TestScoringRuleMatches_ZeroNonRequiredSpecsIsVacuouslyTrue(t *testing.T) {
	rule := ScoringRule{Specs: []Spec{{Field: "audio_codec", Eq: stringPtr("dts"), Required: true}}}
	facts := Facts{File: FileFacts{AudioCodec: "dts"}}
	if !scoringRuleMatches(rule, facts, nil) {
		t.Error("scoringRuleMatches = false, want true (all required specs matched, no optional specs to fail)")
	}
}

func TestSpecMatches_NegateInvertsTheOperatorResult(t *testing.T) {
	spec := Spec{Field: "title", Matches: "(?i)upscal", Negate: true}
	if specMatches(spec, Facts{Release: ReleaseFacts{Title: "Movie 2160p Upscaled"}}, nil) {
		t.Error("specMatches = true, want false (negated match on a title that does match)")
	}
	if !specMatches(spec, Facts{Release: ReleaseFacts{Title: "Movie 2160p Remux"}}, nil) {
		t.Error("specMatches = false, want true (negated match on a title that does not match)")
	}
}

func TestSpecMatches_InPlaceholderUsesCallerPreferredList(t *testing.T) {
	spec := Spec{Field: "release_group", In: &InClause{Placeholder: true}}
	facts := Facts{File: FileFacts{ReleaseGroup: "GROUPX"}}
	if specMatches(spec, facts, []string{"GROUPX"}) != true {
		t.Error("specMatches = false, want true (release group is in the caller's preferred list)")
	}
	if specMatches(spec, facts, []string{"OTHER"}) != false {
		t.Error("specMatches = true, want false (release group is not in the caller's preferred list)")
	}
}

func TestSpecMatches_InLiteralList(t *testing.T) {
	spec := Spec{Field: "audio_codec", In: &InClause{Values: []string{"dts", "truehd"}}}
	facts := Facts{File: FileFacts{AudioCodec: "TrueHD"}}
	if !specMatches(spec, facts, nil) {
		t.Error("specMatches = false, want true (case-insensitive match against a literal in-list)")
	}
}

func TestSpecMatches_Has(t *testing.T) {
	spec := Spec{Field: "edition_tokens", Has: "remux"}
	if !specMatches(spec, Facts{File: FileFacts{EditionTokens: []string{"remux", "extended"}}}, nil) {
		t.Error("specMatches = false, want true")
	}
	if specMatches(spec, Facts{File: FileFacts{EditionTokens: []string{"extended"}}}, nil) {
		t.Error("specMatches = true, want false")
	}
}

func TestSpecMatches_NumericComparisons(t *testing.T) {
	facts := Facts{Release: ReleaseFacts{Seeders: 20}}
	if !specMatches(Spec{Field: "seeders", GTE: float64Ptr(20)}, facts, nil) {
		t.Error("gte 20 against seeders=20 should match")
	}
	if specMatches(Spec{Field: "seeders", GT: float64Ptr(20)}, facts, nil) {
		t.Error("gt 20 against seeders=20 should not match")
	}
	if !specMatches(Spec{Field: "seeders", LTE: float64Ptr(20)}, facts, nil) {
		t.Error("lte 20 against seeders=20 should match")
	}
	if specMatches(Spec{Field: "seeders", LT: float64Ptr(20)}, facts, nil) {
		t.Error("lt 20 against seeders=20 should not match")
	}
}

func TestSpecMatches_MissingFieldNeverMatches(t *testing.T) {
	spec := Spec{Field: "seeders", GTE: float64Ptr(1)}
	if specMatches(spec, Facts{}, nil) {
		t.Error("specMatches = true, want false for a field with no data")
	}
}

func TestEvaluateScoring_SumsEveryMatchingRule(t *testing.T) {
	rules := []ScoringRule{
		{Name: "a", Score: 10, Specs: []Spec{{Field: "audio_codec", Eq: stringPtr("dts"), Required: true}}},
		{Name: "b", Score: 5, Specs: []Spec{{Field: "audio_codec", Eq: stringPtr("aac"), Required: true}}},
	}
	facts := Facts{File: FileFacts{AudioCodec: "dts"}}
	components := evaluateScoring(rules, facts, nil)
	if len(components) != 1 || components[0].Rule != "a" || components[0].Delta != 10 {
		t.Errorf("components = %+v, want exactly rule a with delta 10", components)
	}
}

func TestScoringRuleMatches_LyricsLanguageIsAListField(t *testing.T) {
	rule := ScoringRule{Specs: []Spec{{Field: "lyrics_languages", Has: "de", Required: true}}}
	if !scoringRuleMatches(rule, Facts{File: FileFacts{LyricsLanguages: []string{"en", "de"}}}, nil) {
		t.Error("lyrics in de and en: want the rule to match de")
	}
	if scoringRuleMatches(rule, Facts{}, nil) {
		t.Error("a file with no stated lyrics language must not match")
	}
}

func TestEvaluate_FreeleechAddsAScaledComponentAndNothingElseMoves(t *testing.T) {
	profile := Profile{Compare: []string{"score"}}
	facts := func(factor *float64) Facts { return Facts{Release: ReleaseFacts{DownloadVolumeFactor: factor}} }
	weight := func(value float64) *float64 { return &value }
	for _, tc := range []struct {
		name    string
		profile Profile
		factor  *float64
		want    []model.ScoreComponent
	}{
		{"freeleech at the default weight", profile, float64Ptr(0), []model.ScoreComponent{{Rule: "freeleech", Label: "freeleech", Delta: 1}}},
		{"half freeleech is half the weight", profile, float64Ptr(0.5), []model.ScoreComponent{{Rule: "freeleech", Label: "freeleech", Delta: 0.5}}},
		{"a normal download adds nothing", profile, float64Ptr(1), nil},
		{"a download counted double is not penalised here", profile, float64Ptr(2), nil},
		{"an indexer that does not say adds nothing", profile, nil, nil},
		{"the profile's own weight", Profile{Compare: []string{"score"}, FreeleechScore: weight(4)}, float64Ptr(0), []model.ScoreComponent{{Rule: "freeleech", Label: "freeleech", Delta: 4}}},
		{"a weight of zero switches it off", Profile{Compare: []string{"score"}, FreeleechScore: weight(0)}, float64Ptr(0), nil},
	} {
		got := Evaluate(tc.profile, facts(tc.factor), nil)
		if !reflect.DeepEqual(got.Components, tc.want) {
			t.Errorf("%s: components = %+v, want %+v", tc.name, got.Components, tc.want)
		}
	}
}

func TestEvaluate_FreeleechNeverMovesATierOrAnOutcome(t *testing.T) {
	profile := Profile{Compare: []string{"video_codec", "score"}, Tiers: map[string][][]string{"video_codec": {{"hevc"}, {"h264"}}}}
	free := Evaluate(profile, Facts{Release: ReleaseFacts{DownloadVolumeFactor: float64Ptr(0)}, File: FileFacts{VideoCodec: "h264"}}, nil)
	paid := Evaluate(profile, Facts{File: FileFacts{VideoCodec: "hevc"}}, nil)
	if free.Outcome != paid.Outcome || !reflect.DeepEqual(free.Gates, paid.Gates) {
		t.Errorf("free %+v, paid %+v: freeleech changed a gate or the outcome", free, paid)
	}
	if winner, tier := model.Compare(free.Quality, paid.Quality); winner != 1 || tier != 0 {
		t.Errorf("Compare = %d at tier %d, want the paid hevc ahead (1) decided by the codec tier (0)", winner, tier)
	}
	if free.Score() <= paid.Score() {
		t.Errorf("score %v vs %v: the freeleech release has no score edge", free.Score(), paid.Score())
	}
}

func TestValidateStrict_FreeleechScoreMustBeWithinBounds(t *testing.T) {
	for document, wantProblems := range map[string]int{
		`{"freeleech_score": 3}`: 0, `{"freeleech_score": 0}`: 0, `{"freeleech_score": -1}`: 1, `{"freeleech_score": 1001}`: 1,
	} {
		if got := ValidateStrict([]byte(document)); len(got) != wantProblems {
			t.Errorf("%s: problems = %+v, want %d", document, got, wantProblems)
		}
	}
}

func TestEvaluate_AFreeleechReleaseHasTheWholeDecisionAsData(t *testing.T) {
	got := Evaluate(Profile{Compare: []string{"score"}}, Facts{Release: ReleaseFacts{DownloadVolumeFactor: float64Ptr(0.5)}}, nil)
	want := model.Decision{
		Outcome:    model.OutcomeAccept,
		Quality:    model.QualityVector{Tiers: []model.TierValue{{Dimension: "score", Label: "n/a", Detail: "tie-break is the additive score stage, not a tier"}}},
		Components: []model.ScoreComponent{{Rule: "freeleech", Label: "freeleech", Delta: 0.5}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decision = %+v, want %+v", got, want)
	}
}

func TestEvaluate_AFastPeerBreaksATie(t *testing.T) {
	profile := Profile{Compare: []string{"score"}}
	for speed, want := range map[int64][]model.ScoreComponent{
		0: nil, 499_999: nil, 500_000: {{Rule: "fast_peer", Label: "fast peer", Delta: 1}},
	} {
		if got := Evaluate(profile, Facts{Release: ReleaseFacts{PeerBytesPerSec: speed}}, nil); !reflect.DeepEqual(got.Components, want) {
			t.Errorf("%d: components = %+v, want %+v", speed, got.Components, want)
		}
	}
}
