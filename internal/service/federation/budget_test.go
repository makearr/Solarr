package federation_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

func TestShare(t *testing.T) {
	self := instancelink.Member{IP: "203.0.113.5", Providers: []string{"a", "b"}}
	peer := func(ip string, mode settings.PeerIPMode, online bool, providers ...string) federation.Sharer {
		return federation.Sharer{Member: instancelink.Member{IP: ip, Providers: providers}, Online: online, Mode: mode}
	}
	for name, test := range map[string]struct {
		self  instancelink.Member
		peers []federation.Sharer
		want  map[string]int
	}{
		"alone":              {self, nil, map[string]int{}},
		"same address":       {self, []federation.Sharer{peer("203.0.113.5", settings.PeerIPAuto, true, "a", "c")}, map[string]int{"a": 2}},
		"two more":           {self, []federation.Sharer{peer("203.0.113.5", settings.PeerIPAuto, true, "a"), peer("", settings.PeerIPAuto, true, "a", "b")}, map[string]int{"a": 3, "b": 2}},
		"other address":      {self, []federation.Sharer{peer("198.51.100.7", settings.PeerIPAuto, true, "a")}, map[string]int{}},
		"said to be same":    {self, []federation.Sharer{peer("198.51.100.7", settings.PeerIPSame, true, "a")}, map[string]int{"a": 2}},
		"said to be another": {self, []federation.Sharer{peer("203.0.113.5", settings.PeerIPDifferent, true, "a")}, map[string]int{}},
		"offline":            {self, []federation.Sharer{peer("203.0.113.5", settings.PeerIPSame, false, "a")}, map[string]int{}},
		"own unknown":        {instancelink.Member{Providers: []string{"a"}}, []federation.Sharer{peer("198.51.100.7", settings.PeerIPAuto, true, "a")}, map[string]int{"a": 2}},
	} {
		if got := federation.Share(test.self, test.peers); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}
