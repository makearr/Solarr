package settings_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestPrioritySettings_DefaultsWhenNothingIsStored(t *testing.T) {
	cache, _ := newCache(t)
	got := cache.Snapshot().PrioritySettings()
	want := settings.PrioritySettings{
		UserRequestWeight: settings.DefaultPriorityUserRequestWeight,
		NewReleaseWeight:  settings.DefaultPriorityNewReleaseWeight,
		GapWeight:         settings.DefaultPriorityGapWeight,
		UpgradeWeight:     settings.DefaultPriorityUpgradeWeight,
		NewReleaseDays:    settings.DefaultPriorityNewReleaseDays,
		HuntMode:          "oldest_searched",
	}
	if got.SearchesPerHour == nil || *got.SearchesPerHour != settings.DefaultSearchesPerHour {
		t.Errorf("SearchesPerHour = %v, want %d", got.SearchesPerHour, settings.DefaultSearchesPerHour)
	}
	got.RSSFreshHours, got.SearchesPerHour, got.RequestShares, got.SearchSplit = nil, nil, nil, nil
	if got != want {
		t.Errorf("PrioritySettings = %+v, want the shipped defaults %+v", got, want)
	}
}

func TestSetPrioritySettings_KeepsTheSearchBudgetWhenLeftOut(t *testing.T) {
	cache, cl := newCache(t)
	three := int64(3)
	base := settings.PrioritySettings{UserRequestWeight: 40, NewReleaseWeight: 30, GapWeight: 20, UpgradeWeight: 10, NewReleaseDays: 7}
	withBudget := base
	withBudget.SearchesPerHour = &three
	if err := cache.SetPrioritySettings(t.Context(), cl, withBudget); err != nil {
		t.Fatalf("SetPrioritySettings: %v", err)
	}
	if err := cache.SetPrioritySettings(t.Context(), cl, base); err != nil {
		t.Fatalf("SetPrioritySettings: %v", err)
	}
	if got := cache.Snapshot().PrioritySettings().SearchesPerHour; got == nil || *got != 3 {
		t.Errorf("SearchesPerHour = %v, want 3 kept", got)
	}
	tooMany := int64(5000)
	withBudget.SearchesPerHour = &tooMany
	if err := cache.SetPrioritySettings(t.Context(), cl, withBudget); err == nil {
		t.Error("SetPrioritySettings accepted 5000 searches an hour")
	}
}

func TestSetPrioritySettings_TheRSSFreshnessWindowDefaultsKeepsAndIsBounded(t *testing.T) {
	cache, cl := newCache(t)
	if got := cache.Snapshot().PrioritySettings().RSSFreshHours; got == nil || *got != settings.DefaultRSSFreshHours {
		t.Fatalf("RSSFreshHours = %v, want %d", got, settings.DefaultRSSFreshHours)
	}
	base := settings.PrioritySettings{UserRequestWeight: 40, NewReleaseWeight: 30, GapWeight: 20, UpgradeWeight: 10, NewReleaseDays: 7}
	hours := int64(72)
	withHours := base
	withHours.RSSFreshHours = &hours
	if err := cache.SetPrioritySettings(t.Context(), cl, withHours); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetPrioritySettings(t.Context(), cl, base); err != nil {
		t.Fatal(err)
	}
	if got := cache.Snapshot().PrioritySettings().RSSFreshHours; got == nil || *got != 72 {
		t.Errorf("RSSFreshHours = %v, want 72 kept when left out", got)
	}
	for _, bad := range []int64{0, -1, 1_000_000} {
		withHours.RSSFreshHours = &bad
		if err := cache.SetPrioritySettings(t.Context(), cl, withHours); err == nil {
			t.Errorf("SetPrioritySettings accepted %d hours", bad)
		}
	}
}

func TestSetPrioritySettings_RoundTrips(t *testing.T) {
	cache, cl := newCache(t)
	want := settings.PrioritySettings{
		UserRequestWeight: 50, NewReleaseWeight: 35, GapWeight: 15, UpgradeWeight: 5, NewReleaseDays: 14,
		HuntMode: "newest_release",
	}
	if err := cache.SetPrioritySettings(t.Context(), cl, want); err != nil {
		t.Fatalf("SetPrioritySettings: %v", err)
	}
	got := cache.Snapshot().PrioritySettings()
	got.RSSFreshHours, got.SearchesPerHour, got.RequestShares, got.SearchSplit = nil, nil, nil, nil
	if got != want {
		t.Errorf("PrioritySettings = %+v, want %+v", got, want)
	}
}

func TestSetPrioritySettings_RejectsANegativeWeight(t *testing.T) {
	cache, cl := newCache(t)
	err := cache.SetPrioritySettings(t.Context(), cl, settings.PrioritySettings{
		UserRequestWeight: -1, NewReleaseWeight: 30, GapWeight: 20, UpgradeWeight: 10, NewReleaseDays: 7,
	})
	if err == nil {
		t.Fatal("a negative weight was accepted")
	}
}

func TestSetPrioritySettings_RejectsNonPositiveNewReleaseDays(t *testing.T) {
	cache, cl := newCache(t)
	err := cache.SetPrioritySettings(t.Context(), cl, settings.PrioritySettings{
		UserRequestWeight: 40, NewReleaseWeight: 30, GapWeight: 20, UpgradeWeight: 10, NewReleaseDays: 0,
	})
	if err == nil {
		t.Fatal("a zero new_release_days was accepted")
	}
}

func TestSetPrioritySettings_TheRequestSharesDefaultKeepAndNeverShutALaneOut(t *testing.T) {
	cache, cl := newCache(t)
	if got := cache.Snapshot().RequestShares(); got != settings.DefaultRequestShares {
		t.Fatalf("RequestShares = %+v, want %+v", got, settings.DefaultRequestShares)
	}
	base := settings.PrioritySettings{UserRequestWeight: 40, NewReleaseWeight: 30, GapWeight: 20, UpgradeWeight: 10, NewReleaseDays: 7}
	withShares := base
	withShares.RequestShares = &settings.RequestShares{User: 50, Fresh: 30, Background: 20}
	if err := cache.SetPrioritySettings(t.Context(), cl, withShares); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetPrioritySettings(t.Context(), cl, base); err != nil {
		t.Fatal(err)
	}
	if got := cache.Snapshot().RequestShares(); got != *withShares.RequestShares {
		t.Errorf("RequestShares = %+v, want %+v kept when left out", got, *withShares.RequestShares)
	}
	for _, bad := range []settings.RequestShares{{User: 0, Fresh: 20, Background: 10}, {User: 70, Fresh: 20, Background: 0}, {User: 5000, Fresh: 1, Background: 1}} {
		withShares.RequestShares = &bad
		if err := cache.SetPrioritySettings(t.Context(), cl, withShares); err == nil {
			t.Errorf("SetPrioritySettings accepted %+v", bad)
		}
	}
}

func TestSetPrioritySettings_TheSearchSplitDefaultsKeepsAndRefusesNothingToSearch(t *testing.T) {
	cache, cl := newCache(t)
	if got := cache.Snapshot().SearchSplit(); got != settings.DefaultSearchSplit {
		t.Fatalf("SearchSplit = %+v, want %+v", got, settings.DefaultSearchSplit)
	}
	base := settings.PrioritySettings{UserRequestWeight: 40, NewReleaseWeight: 30, GapWeight: 20, UpgradeWeight: 10, NewReleaseDays: 7}
	withSplit := base
	withSplit.SearchSplit = &settings.SearchSplit{New: 5, Gap: 0, Upgrade: 1}
	if err := cache.SetPrioritySettings(t.Context(), cl, withSplit); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetPrioritySettings(t.Context(), cl, base); err != nil {
		t.Fatal(err)
	}
	if got := cache.Snapshot().SearchSplit(); got != *withSplit.SearchSplit {
		t.Errorf("SearchSplit = %+v, want %+v kept when left out", got, *withSplit.SearchSplit)
	}
	for _, bad := range []settings.SearchSplit{{}, {New: -1, Gap: 1, Upgrade: 1}, {New: 101, Gap: 1, Upgrade: 1}} {
		withSplit.SearchSplit = &bad
		if err := cache.SetPrioritySettings(t.Context(), cl, withSplit); err == nil {
			t.Errorf("SetPrioritySettings accepted %+v", bad)
		}
	}
}
