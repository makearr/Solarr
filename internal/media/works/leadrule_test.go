package works_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func TestLeadRuleFollowsTheThresholdAndASecondOpinion(t *testing.T) {
	raised := func() float64 { return 0.95 }
	for name, test := range map[string]struct {
		configured func() float64
		asked      float64
		want       model.LeadRule
	}{
		"default":                     {nil, 0, model.LeadRule{On: true}},
		"configured":                  {raised, 0.95, model.LeadRule{On: true}},
		"raised for a second opinion": {nil, 0.95, model.LeadRule{}},
	} {
		if got := works.LeadRule(nil, 3, test.configured, batch.MatchRequest{Threshold: test.asked, Rivals: nil}); got.On != test.want.On {
			t.Errorf("%s: rule = %+v, want %+v", name, got, test.want)
		}
	}
}

type cachedCategories struct{ cache *settings.Cache }

func (c cachedCategories) Category(id int64) (settings.Category, bool) {
	return c.cache.Snapshot().Category(id)
}

func TestLeadRuleIsOffWhereTheLibrarySwitchedItOff(t *testing.T) {
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewSystem(), store.Config{Name: "settings", Path: filepath.Join(directory, "settings.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatal(err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatal(err)
	}
	category, err := cache.CreateCategory(t.Context(), "movie", "Films", 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := works.LeadRule(cachedCategories{cache}, category.ID, nil, batch.MatchRequest{Threshold: 0, Rivals: nil}); !got.On {
		t.Errorf("rule = %+v, want it on by default", got)
	}
	if err := cache.SetLibrarySettings(t.Context(), category.ID, map[string]json.RawMessage{settings.ClearLeadKey.Def().Key: json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	if got := works.LeadRule(cachedCategories{cache}, category.ID, nil, batch.MatchRequest{Threshold: 0, Rivals: nil}); got.On {
		t.Errorf("rule = %+v, want it off", got)
	}
}

// Another type's readings keep the rule on though the request raised the floor, so the pool can be decided.
func TestLeadRuleIsOnWithReadingsToWeigh(t *testing.T) {
	rivals := []model.Identification{{Strategy: model.EvidenceOtherType}}
	if got := works.LeadRule(nil, 3, nil, batch.MatchRequest{Threshold: 0.95, Rivals: rivals}); !got.On || len(got.Rivals) != 1 {
		t.Errorf("rule = %+v, want it on with the reading", got)
	}
}

// A caller that asks the other types first keeps the rule from placing.
func TestLeadRuleIsOffWhileDeferred(t *testing.T) {
	if got := works.LeadRule(nil, 3, nil, batch.MatchRequest{DeferLead: true}); got.On {
		t.Errorf("rule = %+v, want it off", got)
	}
}
