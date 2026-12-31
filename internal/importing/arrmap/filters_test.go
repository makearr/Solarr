package arrmap

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

func TestConvertFilter(t *testing.T) {
	fields := map[string]listfilter.Field{
		"title": {Kind: listfilter.Text}, "genre": {Kind: listfilter.Text}, "tag": {Kind: listfilter.Text}, "network": {Kind: listfilter.Text},
		"original_language": {Kind: listfilter.Text}, "monitored": {Kind: listfilter.Bool}, "size_mb": {Kind: listfilter.Number},
		"path": {Kind: listfilter.Text}, "next_airing": {Kind: listfilter.Date},
		"status": {Kind: listfilter.Enum, Choices: []string{"released", "in_cinemas"}}, "profile": {Kind: listfilter.Enum, Valid: func(string) bool { return true }},
	}
	here := int64(7)
	names := FilterNames{Tags: map[int64]string{3: "kids"}, Profile: func(id int64) *int64 {
		if id == 4 {
			return &here
		}
		return nil
	}}
	rule := func(key, op, value string) arrimport.CustomFilterRule {
		return arrimport.CustomFilterRule{Key: key, Type: op, Value: json.RawMessage(value)}
	}
	type rules = []arrimport.CustomFilterRule
	type want = []listfilter.Condition
	for name, test := range map[string]struct {
		list    string
		rules   rules
		want    want
		missing []string
	}{
		"a genre is a whole entry, a network a part of the name": {"series",
			rules{rule("genres", "contains", `["Drama"]`), rule("network", "contains", `["Chan"]`)},
			want{{Field: "genre", Op: "is", Value: "Drama"}, {Field: "network", Op: "contains", Value: "Chan"}}, nil},
		"ids become names, bytes megabytes, languages codes": {"movieIndex",
			rules{rule("tags", "notContains", `[3]`), rule("qualityProfileId", "equal", `[4]`), rule("sizeOnDisk", "lessThan", `[1572864]`), rule("originalLanguage", "equal", `["German"]`)},
			want{{Field: "tag", Op: "is_not", Value: "kids"}, {Field: "profile", Op: "is", Value: "7"}, {Field: "size_mb", Op: "lt", Value: "1.5"}, {Field: "original_language", Op: "is", Value: "de"}}, nil},
		"a negated switch is the other way round": {"series", rules{rule("monitored", "notEqual", `[true]`)}, want{{Field: "monitored", Op: "is", Value: "false"}}, nil},
		"none of several is several conditions": {"series", rules{rule("genres", "notContains", `["Drama","News"]`)},
			want{{Field: "genre", Op: "is_not", Value: "Drama"}, {Field: "genre", Op: "is_not", Value: "News"}}, nil},
		"any of several cannot be said":          {"series", rules{rule("genres", "contains", `["Drama","News"]`)}, nil, []string{"genres"}},
		"one rule missing leaves the filter out": {"movieIndex", rules{rule("monitored", "equal", `[true]`), rule("added", "inLast", `{"time":"days","value":3}`)}, nil, []string{"added"}},
		"a profile and a tag that are not here":  {"series", rules{rule("qualityProfileId", "equal", `[9]`), rule("tags", "contains", `[9]`)}, nil, []string{"qualityProfileId", "tags"}},
		"a status spelled differently":           {"movieIndex", rules{rule("status", "equal", `["inCinemas"]`)}, want{{Field: "status", Op: "is", Value: "in_cinemas"}}, nil},
		"a path and an airing span": {"series", rules{rule("path", "contains", `["/tv/kids/"]`), rule("nextAiring", "inNext", `[{"time":"weeks","value":"2"}]`), rule("nextAiring", "greaterThan", `["2026-05-01T00:00:00Z"]`)},
			want{{Field: "path", Op: "contains", Value: "/tv/kids/"}, {Field: "next_airing", Op: "in_next", Value: "14"}, {Field: "next_airing", Op: "after", Value: "2026-05-01"}}, nil},
		"a span shorter than a day, and a date that is none": {"series", rules{rule("nextAiring", "inNext", `{"time":"hours","value":3}`), rule("nextAiring", "lessThan", `["tomorrow"]`), rule("nextAiring", "equal", `["2026-05-01"]`)},
			nil, []string{"nextAiring", "nextAiring", "nextAiring"}},
		"a filter of another screen":              {"history", rules{rule("monitored", "equal", `[true]`)}, nil, []string{"history"}},
		"a status this list does not have at all": {"series", rules{rule("status", "equal", `["deleted"]`)}, nil, []string{"status"}},
	} {
		got, missing := ConvertFilter(arrimport.CustomFilter{Type: test.list, Label: name, Filters: test.rules}, fields, names)
		if !reflect.DeepEqual(got, test.want) || !reflect.DeepEqual(missing, test.missing) {
			t.Errorf("%s: %+v missing %q, want %+v missing %q", name, got, missing, test.want, test.missing)
		}
	}
}
