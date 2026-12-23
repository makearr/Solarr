package workcatalog_test

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
)

func TestTVProviders_TestAsksOnlyTheNamedProvider(t *testing.T) {
	asked := map[string]int{}
	probe := func(id, key string, fails error) workcatalog.TVProviderProbe {
		made := workcatalog.TVProviderProbe{
			Info: apiserver.TVProviderInfo{ID: id},
			Ping: func(context.Context) error { asked[id]++; return fails },
		}
		if key != "" {
			made.Keyed = func() string { return key }
		}
		return made
	}
	providers := workcatalog.TVProviders{Probes: []workcatalog.TVProviderProbe{
		probe("one", "", nil), probe("two", "", errors.New("refused")), probe("three", "missing", nil),
	}}
	for id, want := range map[string]apiserver.TVProviderResult{
		"one":   {ID: "one", OK: true, Message: "Answered."},
		"two":   {ID: "two", Message: "refused"},
		"three": {ID: "three", Message: "No key stored: add yours to use this provider."},
	} {
		if got, found := providers.Test(t.Context(), id); !found || got != want {
			t.Errorf("Test(%s) = %+v, %v; want %+v", id, got, found, want)
		}
	}
	if len(asked) != 2 || asked["one"] != 1 || asked["two"] != 1 {
		t.Errorf("asked = %v, want one and two once, the keyless one not at all", asked)
	}
	if _, found := providers.Test(t.Context(), "four"); found {
		t.Error("an unknown id was found")
	}
}
