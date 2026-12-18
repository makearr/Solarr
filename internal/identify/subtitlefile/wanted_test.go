package subtitlefile

import (
	"reflect"
	"testing"
)

func TestMissing(t *testing.T) {
	english := Track{Language: "en"}
	for name, test := range map[string]struct {
		rules Rules
		have  []Track
		want  []Want
	}{
		"nothing held wants every language in order": {Rules{Languages: []string{"de", "en"}, Forced: Ignore, HearingImpaired: Any}, nil, []Want{{Language: "de"}, {Language: "en"}}},
		"a held language is not wanted":              {Rules{Languages: []string{"de", "en"}, Forced: Ignore, HearingImpaired: Any}, []Track{english}, []Want{{Language: "de"}}},
		"a forced track is no regular one":           {Rules{Languages: []string{"en"}, Forced: Ignore, HearingImpaired: Any}, []Track{{Language: "en", Forced: true}}, []Want{{Language: "en"}}},
		"forced also wants the forced one":           {Rules{Languages: []string{"en"}, Forced: Also, HearingImpaired: Any}, []Track{english}, []Want{{Language: "en", Forced: true}}},
		"forced also is met by a forced track":       {Rules{Languages: []string{"en"}, Forced: Also, HearingImpaired: Any}, []Track{english, {Language: "en", Forced: true}}, nil},
		"hearing impaired ignored needs a plain one": {Rules{Languages: []string{"en"}, Forced: Ignore, HearingImpaired: Ignore}, []Track{{Language: "en", HearingImpaired: true}}, []Want{{Language: "en"}}},
		"hearing impaired only needs that kind":      {Rules{Languages: []string{"en"}, Forced: Ignore, HearingImpaired: Only}, []Track{english}, []Want{{Language: "en"}}},
		"any hearing impaired track counts":          {Rules{Languages: []string{"en"}, Forced: Ignore, HearingImpaired: Any}, []Track{{Language: "en", HearingImpaired: true}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Missing(test.rules, test.have); !reflect.DeepEqual(got, test.want) {
				t.Errorf("Missing = %+v, want %+v", got, test.want)
			}
		})
	}
}
