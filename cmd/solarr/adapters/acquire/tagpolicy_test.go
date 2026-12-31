package acquire_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/acquire"
	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func newTagLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return opened
}

func TestTagPolicies_EffectsSayWhichTagDecidesAndWhatIsOverruled(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := newTagLibrary(t)
	first, err := cache.CreateQualityProfile(t.Context(), "First", `{"compare":["score"]}`, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	second, err := cache.CreateQualityProfile(t.Context(), "Second", `{"compare":["score"]}`, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var workID int64
	if err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		work, err := librarydb.New(tx).CreateWork(ctx, librarydb.CreateWorkParams{
			MediaType: first.MediaType, CanonicalTitle: "Invented Work", SortTitle: "Invented Work", AddedAt: 1, UpdatedAt: 1,
		})
		workID = work.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	people := library.NewPeople(opened)
	tag := func(name string, parent int64) int64 {
		id, err := people.CreateTag(t.Context(), name, "", parent)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	parent := tag("Kept", 0)
	child := tag("Live", parent)
	tag("Idle", 0)
	if err := people.SetUserTags(t.Context(), workID, "", []string{"Live"}); err != nil {
		t.Fatal(err)
	}
	policies := acquire.TagPolicies{
		Policies: library.NewTagPolicies(opened), Tags: people, Settings: cache, Works: library.NewWorks(opened),
		Filters: library.NewReleaseFilters(opened), Store: opened,
	}
	for id, profile := range map[int64]int64{child: first.ID, parent: second.ID} {
		if err := policies.Set(t.Context(), id, gen.TagPolicy{QualityProfileIds: []int64{profile}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := policies.Set(t.Context(), child, gen.TagPolicy{QualityProfileIds: []int64{first.ID, second.ID}}); !errors.Is(err, apiserver.ErrInvalidChoice) {
		t.Errorf("two profiles of one type = %v, want it refused", err)
	}
	if err := policies.Set(t.Context(), child, gen.TagPolicy{IndexerIds: []int64{99}}); !errors.Is(err, apiserver.ErrInvalidChoice) {
		t.Errorf("an unknown indexer = %v, want it refused", err)
	}
	effects, err := policies.Effects(t.Context(), workID)
	if err != nil {
		t.Fatal(err)
	}
	want := gen.TagEffects{Tags: []gen.TagEffect{
		{Id: child, Name: "Live", QualityProfile: "First", Indexers: []string{}, Webhooks: []string{}},
		{Id: parent, Name: "Kept", QualityProfile: "Second", ProfileOverruled: true, Indexers: []string{}, Webhooks: []string{}},
	}}
	if !reflect.DeepEqual(effects, want) {
		t.Errorf("effects = %+v, want %+v", effects, want)
	}
	if _, err := policies.Effects(t.Context(), workID+1); !errors.Is(err, apiserver.ErrWorkUnknown) {
		t.Errorf("an unknown item = %v", err)
	}
}
