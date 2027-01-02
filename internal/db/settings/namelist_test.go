package settings_test

import (
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/platform/config"
)

func TestTheShippedListCanOnlyBeTurnedOnOrOff(t *testing.T) {
	cache, _ := newCache(t)
	all, err := cache.NameLists(t.Context())
	if err != nil || len(all) != 5 {
		t.Fatalf("seeded = %+v, %v", all, err)
	}
	var shipped settings.NameList
	for _, list := range all {
		if list.Kind == settings.NameListDefault && list.Purpose == settings.PurposeAlias && list.Enabled {
			shipped = list
		}
	}
	changed, err := cache.UpdateNameList(t.Context(), shipped.ID, settings.NameListRequest{Name: "Mine", Kind: settings.NameListURL, Location: "https://lists.example/a"})
	if err != nil {
		t.Fatal(err)
	}
	want := shipped
	want.Enabled = false
	if changed != want {
		t.Fatalf("changed = %+v, want %+v", changed, want)
	}
	if err := cache.DeleteNameList(t.Context(), shipped.ID); !errors.Is(err, settings.ErrBuiltinList) {
		t.Fatalf("delete = %v", err)
	}
	var problems config.Problems
	if _, err := cache.CreateNameList(t.Context(), settings.NameListRequest{Name: "Two", Purpose: settings.PurposeAlias, Kind: settings.NameListDefault, Format: "csv", RefreshHours: 24}); !errors.As(err, &problems) {
		t.Fatalf("create = %v", err)
	}
}

// The group list would refuse much of what people download today, so it waits to be turned on.
func TestOnlyTheShippedGroupListStartsOff(t *testing.T) {
	cache, _ := newCache(t)
	all, err := cache.NameLists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range all {
		if groups := list.Location == "groups"; list.Enabled == groups {
			t.Errorf("%s (%s) enabled = %v", list.Name, list.Purpose, list.Enabled)
		}
	}
}

func TestOwnBlockEntriesJudgeAtOnce(t *testing.T) {
	cache, _ := newCache(t)
	all, err := cache.NameLists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var own int64
	for _, list := range all {
		if list.Purpose == settings.PurposeBlock && list.Kind == settings.NameListOwn {
			own = list.ID
		}
	}
	release := blockrules.Release{Title: "Copper.Lantern.2019.3D", Wanted: []string{"Copper Lantern"}}
	blocked := func() int { return len(cache.Snapshot().BlockRules().Match(release)) }
	id, err := cache.SaveBlockEntry(t.Context(), own, 0, listfile.Block{Value: "3D"})
	if err != nil || blocked() != 1 {
		t.Fatalf("added: %v, %d", err, blocked())
	}
	if again, err := cache.SaveBlockEntry(t.Context(), own, 0, listfile.Block{Value: "3d", Allow: true}); err != nil || again != id || blocked() != 0 {
		t.Fatalf("added again: %d, %v, %d", again, err, blocked())
	}
	if _, err := cache.SaveBlockEntry(t.Context(), own, id, listfile.Block{Value: "3d"}); err != nil || blocked() != 1 {
		t.Fatalf("changed: %v, %d", err, blocked())
	}
	if err := cache.DeleteBlockEntry(t.Context(), own, id); err != nil || blocked() != 0 {
		t.Fatalf("removed: %v, %d", err, blocked())
	}
}
