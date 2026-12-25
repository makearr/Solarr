package federation

import (
	"testing"

	"github.com/makearr/Solarr/internal/platform/instancelink"
)

func TestYields_TheLowerInstanceIDGoesOn(t *testing.T) {
	getting := func(id string, whole bool, parts ...string) []PeerHaving {
		return []PeerHaving{{PeerID: 4, InstanceID: id, Having: instancelink.Having{GettingWhole: whole, GettingParts: parts}}}
	}
	for name, one := range map[string]struct {
		self    string
		answers []PeerHaving
		parts   []string
		yields  bool
	}{
		"a lower one has the whole":          {"b", getting("a", true), nil, true},
		"the other side of the same pair":    {"a", getting("b", true), nil, false},
		"parts that overlap":                 {"b", getting("a", false, "s01e01"), []string{"s01e01", "s01e02"}, true},
		"parts apart":                        {"b", getting("a", false, "s01e03"), []string{"s01e01"}, false},
		"a whole release over its parts":     {"b", getting("a", false, "s01e03"), nil, true},
		"parts of a whole it is getting":     {"b", getting("a", true), []string{"s01e01"}, true},
		"nothing on its way":                 {"b", getting("a", false), nil, false},
		"nobody":                             {"b", nil, nil, false},
		"a higher one getting the same part": {"a", getting("b", false, "s01e01"), []string{"s01e01"}, false},
	} {
		if _, yields := Yields(one.self, one.answers, one.parts); yields != one.yields {
			t.Errorf("%s: yields %v", name, yields)
		}
	}
	if _, found := Getting(getting("a", false, "s01e01")); found {
		t.Error("a part download holds the whole item")
	}
	if peer, found := Getting(getting("z", true)); !found || peer != 4 {
		t.Errorf("a whole download: %d %v", peer, found)
	}
}
