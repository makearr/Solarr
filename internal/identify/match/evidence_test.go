package match

import (
	"math"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

var testProfile = Profile{Bias: -1, Weights: map[Kind]Weight{
	KindTitle: {Agree: 3, Disagree: 3}, KindTags: {Agree: 2, Disagree: 1}, KindRuntime: {Agree: 1, Disagree: 2},
	KindLearned: {Agree: 5, Disagree: 5},
}}

func logistic(x float64) float64 { return 1 / (1 + math.Exp(-x)) }

func TestCombine(t *testing.T) {
	name := func(kind Kind, agreement float64) Signal {
		return Signal{Kind: kind, Source: SourceName, Agreement: agreement, Reliability: 1}
	}
	cases := map[string]struct {
		signals []Signal
		want    float64
	}{
		"nothing is only the bias": {nil, logistic(-1)},
		"independent agreement outweighs one unreliable mismatch": {[]Signal{
			{Kind: KindTitle, Source: SourceName, Agreement: 0, Reliability: 0.2},
			{Kind: KindTags, Source: SourceTags, Agreement: 1, Reliability: 1},
			{Kind: KindRuntime, Source: SourceProbe, Agreement: 1, Reliability: 1},
		}, logistic(-1 - 0.6 + 2 + 1)},
		"a copy of one source counts once": {[]Signal{name(KindTitle, 1), name(KindTitle, 1)}, logistic(2)},
		"two sources count twice":          {[]Signal{name(KindTitle, 1), {Kind: KindTitle, Source: SourceFolder, Agreement: 1, Reliability: 1}}, logistic(5)},
		"the strongest of a group counts":  {[]Signal{name(KindTitle, 0.6), name(KindTitle, 0)}, logistic(-4)},
		"half agreement says nothing":      {[]Signal{name(KindTitle, 0.5)}, logistic(-1)},
		"corrections are capped":           {[]Signal{{Kind: KindLearned, Source: SourceLearned, Agreement: 1, Reliability: 1}}, logistic(0)},
		"a contradiction caps":             {[]Signal{name(KindTitle, 1), {Kind: KindNumber, Source: SourceName, Contradiction: true}}, contradictedCap},
	}
	for label, c := range cases {
		if got := Combine(testProfile, c.signals).Confidence; math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: confidence %v, want %v", label, got, c.want)
		}
	}
}

func TestCombineExplainsLargestFirst(t *testing.T) {
	got := Combine(testProfile, []Signal{
		{Kind: KindRuntime, Source: SourceProbe, Agreement: 0, Reliability: 0.5, Contradiction: true},
		{Kind: KindTitle, Source: SourceName, Agreement: 1, Reliability: 1},
	})
	want := Verdict{Confidence: contradictedCap, Contradiction: KindRuntime, Shares: []model.SignalShare{
		{Kind: "title", Source: "name", Agreement: 1, Reliability: 1, Share: 3},
		{Kind: "runtime", Source: "probe", Agreement: 0, Reliability: 0.5, Share: -1},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
