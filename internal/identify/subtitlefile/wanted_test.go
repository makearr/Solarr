package subtitlefile

import (
	"reflect"
	"testing"
)

func TestMissing(t *testing.T) {
	english := Track{Language: "en"}
	noForced := Policy{DropForced: true}
	for name, test := range map[string]struct {
		rules Rules
		have  []Track
		want  []Want
	}{
		"nothing held wants every language in order": {Rules{[]string{"de", "en"}, noForced}, nil, []Want{{Language: "de"}, {Language: "en"}}},
		"a held language is not wanted":              {Rules{[]string{"de", "en"}, noForced}, []Track{english}, []Want{{Language: "de"}}},
		"a forced track is no regular one":           {Rules{[]string{"en"}, noForced}, []Track{{Language: "en", Forced: true}}, []Want{{Language: "en"}}},
		"searched forced ones are wanted besides":    {Rules{Languages: []string{"en"}, Policy: Policy{SearchForced: true}}, []Track{english}, []Want{{Language: "en", Forced: true}}},
		"kept ones are never missing":                {Rules{Languages: []string{"en"}}, []Track{english}, nil},
		"and met by a forced track":                  {Rules{Languages: []string{"en"}, Policy: Policy{SearchForced: true}}, []Track{english, {Language: "en", Forced: true}}, nil},
		"dropped hearing impaired needs a plain one": {Rules{[]string{"en"}, Policy{DropForced: true, HearingImpaired: Drop}}, []Track{{Language: "en", HearingImpaired: true}}, []Want{{Language: "en"}}},
		"otherwise a hearing impaired track counts":  {Rules{[]string{"en"}, Policy{DropForced: true, HearingImpaired: Prefer}}, []Track{{Language: "en", HearingImpaired: true}}, nil},
		"preferred or not, a plain one is held":      {Rules{[]string{"en"}, Policy{DropForced: true, HearingImpaired: Prefer}}, []Track{english}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Missing(test.rules, test.have); !reflect.DeepEqual(got, test.want) {
				t.Errorf("Missing = %+v, want %+v", got, test.want)
			}
		})
	}
}
