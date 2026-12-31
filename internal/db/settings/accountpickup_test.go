package settings_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

// `solarr user add` writes the database from another process: a second cache over the same store stands for it (B7).
func TestCache_PicksUpAnAccountAddedElsewhere(t *testing.T) {
	cache, store, _, fake := newCacheWithBackupDir(t)
	elsewhere, err := settings.NewCache(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := cache.Account(t.Context(), "ines"); found {
		t.Fatal("an account nobody made")
	}
	if _, err := elsewhere.CreateUser(t.Context(), fake, "ines", "hash", settings.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if user, found := cache.Account(t.Context(), "ines"); !found || user.Role != settings.RoleAdmin {
		t.Errorf("account = %+v, %v", user, found)
	}
	if _, err := elsewhere.CreateUser(t.Context(), fake, "juno", "hash", settings.RoleUser); err != nil {
		t.Fatal(err)
	}
	if err := cache.PickUpAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if names := len(cache.Snapshot().Users()); names != 2 {
		t.Errorf("users = %d, want 2", names)
	}
}
