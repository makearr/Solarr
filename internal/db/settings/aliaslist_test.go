package settings_test

import (
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/config"
)

func TestTheShippedAliasListCanOnlyBeTurnedOnOrOff(t *testing.T) {
	cache, _ := newCache(t)
	all, err := cache.AliasLists(t.Context())
	if err != nil || len(all) != 1 || all[0].Kind != settings.AliasListDefault || !all[0].Enabled {
		t.Fatalf("seeded = %+v, %v", all, err)
	}
	shipped := all[0]
	changed, err := cache.UpdateAliasList(t.Context(), shipped.ID, settings.AliasListRequest{Name: "Mine", Kind: settings.AliasListURL, Location: "https://lists.example/a"})
	if err != nil {
		t.Fatal(err)
	}
	want := shipped
	want.Enabled = false
	if changed != want {
		t.Fatalf("changed = %+v, want %+v", changed, want)
	}
	if err := cache.DeleteAliasList(t.Context(), shipped.ID); !errors.Is(err, settings.ErrBuiltinList) {
		t.Fatalf("delete = %v", err)
	}
	var problems config.Problems
	if _, err := cache.CreateAliasList(t.Context(), settings.AliasListRequest{Name: "Two", Kind: settings.AliasListDefault, Format: "csv", RefreshHours: 24}); !errors.As(err, &problems) {
		t.Fatalf("create = %v", err)
	}
}
