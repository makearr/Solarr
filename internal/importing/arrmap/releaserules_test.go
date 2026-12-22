package arrmap_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/arrmap"
)

func releaseRules(t *testing.T, payload string) arrmap.ReleaseRules {
	t.Helper()
	var rules arrmap.ReleaseRules
	if err := json.Unmarshal([]byte(payload), &rules); err != nil {
		t.Fatal(err)
	}
	return rules
}

const invented = `{
"Profiles": [
  {"name":"everyone","enabled":true,"required":["flac","/\\bCD\\b/"],"ignored":["vinyl","/(?<!a)b/"]},
  {"name":"tagged","enabled":true,"tags":[3],"ignored":["cassette"]},
  {"name":"one indexer","enabled":true,"indexerId":4,"ignored":["elsewhere"]},
  {"name":"off","enabled":false,"ignored":["disabled"]}
],
"Formats": [
  {"id":1,"name":"Group","specifications":[{"implementation":"ReleaseTitleSpecification","fields":[{"name":"value","value":"\\bGRP\\b"}]}]},
  {"id":2,"name":"Not","specifications":[{"implementation":"ReleaseTitleSpecification","negate":true,"fields":[{"name":"value","value":"x"}]}]},
  {"id":3,"name":"Size","specifications":[{"implementation":"SizeSpecification"}]},
  {"id":4,"name":"Two","specifications":[{"implementation":"ReleaseTitleSpecification"},{"implementation":"ReleaseTitleSpecification"}]},
  {"id":5,"name":"Banned","specifications":[{"implementation":"ReleaseTitleSpecification","fields":[{"name":"value","value":"bootleg"}]}]},
  {"id":6,"name":"Mild","specifications":[{"implementation":"ReleaseTitleSpecification","fields":[{"name":"value","value":"promo"}]}]},
  {"id":7,"name":"Unscored","specifications":[{"implementation":"SizeSpecification"}]}
],
"Scores": [
  {"id":9,"name":"Lossless","formatItems":[{"format":1,"score":100},{"format":2,"score":50},{"format":3,"score":10},{"format":4,"score":10},{"format":5,"score":-10000},{"format":6,"score":-5},{"format":7,"score":0}]},
  {"id":10,"name":"Strict","minFormatScore":20,"formatItems":[]}
]}`

func TestReleaseRulesOf_TakesTheProfilesOfTheTagsAndTheScoresOfTheQualityProfile(t *testing.T) {
	rules := releaseRules(t, invented)
	always := []library.ReleaseFilter{
		{Kind: "must_contain", Value: "flac"}, {Kind: "must_contain", Value: `\bCD\b`, IsRegex: true},
		{Kind: "must_not_contain", Value: "vinyl"},
	}
	want := append(append([]library.ReleaseFilter{}, always...),
		library.ReleaseFilter{Kind: "must_not_contain", Value: "cassette"},
		library.ReleaseFilter{Kind: "prefer", Value: `\bGRP\b`, IsRegex: true, Score: 100},
		library.ReleaseFilter{Kind: "must_not_contain", Value: "bootleg", IsRegex: true},
		library.ReleaseFilter{Kind: "prefer", Value: "promo", IsRegex: true, Score: -5},
	)
	if got := rules.Of([]int64{3}, 9); !reflect.DeepEqual(got, want) {
		t.Errorf("filters = %+v\nwant %+v", got, want)
	}
	if got := rules.Of(nil, 10); !reflect.DeepEqual(got, always) {
		t.Errorf("without the tag and scores = %+v\nwant %+v", got, always)
	}
}

func TestReleaseRulesUnconverted_NamesEachRuleLeftOutAndWhy(t *testing.T) {
	want := []arrmap.Unconverted{
		{Name: "/(?<!a)b/", Reason: arrmap.UnconvertedPattern},
		{Name: "one indexer", Reason: arrmap.UnconvertedIndexer},
		{Name: "Strict", Reason: arrmap.UnconvertedMinimumScore},
		{Name: "Not", Reason: arrmap.UnconvertedNegated},
		{Name: "Size", Reason: arrmap.UnconvertedNotTitle},
		{Name: "Two", Reason: arrmap.UnconvertedConditions},
	}
	if got := releaseRules(t, invented).Unconverted(); !reflect.DeepEqual(got, want) {
		t.Errorf("unconverted = %+v\nwant %+v", got, want)
	}
}
