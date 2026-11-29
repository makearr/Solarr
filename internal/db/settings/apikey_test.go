package settings_test

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// CreateAPIKey, ListAPIKeys and DeleteAPIKey existed and were exercised only
// indirectly (through UserByAPIKeyHash's own callers) before the HTTP
// surface reached them -- these are the engine layer's own dedicated tests.

func TestCreateAPIKey_RoundTripsAndMarksTheUserOwner(t *testing.T) {
	cache, fake := newCache(t)
	user, err := cache.CreateUser(t.Context(), fake, "avs", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	created, err := cache.CreateAPIKey(t.Context(), fake, user.ID, "scripts", "keyhash", "", time.Time{})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if created.UserID != user.ID || created.Name != "scripts" {
		t.Fatalf("created = %+v, want UserID=%d Name=scripts", created, user.ID)
	}

	found, err := cache.UserByAPIKeyHash(t.Context(), fake, "keyhash")
	if err != nil {
		t.Fatalf("UserByAPIKeyHash: %v", err)
	}
	if found.User.ID != user.ID || found.APIKeyID != created.ID {
		t.Errorf("found = %+v, want user %d key %d", found, user.ID, created.ID)
	}
}

func TestCreateAPIKey_RefusesAMissingUser(t *testing.T) {
	cache, fake := newCache(t)
	if _, err := cache.CreateAPIKey(t.Context(), fake, 404, "scripts", "keyhash", "", time.Time{}); !errors.Is(err, settings.ErrNotFound) {
		t.Fatalf("CreateAPIKey for a missing user = %v, want ErrNotFound", err)
	}
}

func TestListAPIKeys_OnlyTheOwnersOwn(t *testing.T) {
	cache, fake := newCache(t)
	owner, err := cache.CreateUser(t.Context(), fake, "owner", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser(owner): %v", err)
	}
	other, err := cache.CreateUser(t.Context(), fake, "other", "hash", settings.RoleReadonly)
	if err != nil {
		t.Fatalf("CreateUser(other): %v", err)
	}
	if _, err := cache.CreateAPIKey(t.Context(), fake, owner.ID, "owner-key", "hash-a", "", time.Time{}); err != nil {
		t.Fatalf("CreateAPIKey(owner): %v", err)
	}
	if _, err := cache.CreateAPIKey(t.Context(), fake, other.ID, "other-key", "hash-b", "", time.Time{}); err != nil {
		t.Fatalf("CreateAPIKey(other): %v", err)
	}

	keys, err := cache.ListAPIKeys(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 1 || keys[0].Name != "owner-key" {
		t.Fatalf("ListAPIKeys(owner) = %+v, want exactly [owner-key]", keys)
	}
}

// The real guard: DeleteAPIKey's own query deletes by a bare id with no
// ownership check, so the ownership check inside DeleteAPIKey itself is
// what stops one user from revoking another's key by guessing its id.
func TestDeleteAPIKey_RefusesAnotherUsersKey(t *testing.T) {
	cache, fake := newCache(t)
	owner, err := cache.CreateUser(t.Context(), fake, "owner", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser(owner): %v", err)
	}
	other, err := cache.CreateUser(t.Context(), fake, "other", "hash", settings.RoleReadonly)
	if err != nil {
		t.Fatalf("CreateUser(other): %v", err)
	}
	key, err := cache.CreateAPIKey(t.Context(), fake, owner.ID, "owner-key", "hash-a", "", time.Time{})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	if err := cache.DeleteAPIKey(t.Context(), other.ID, key.ID); !errors.Is(err, settings.ErrNotFound) {
		t.Fatalf("DeleteAPIKey by a different user = %v, want ErrNotFound", err)
	}

	keys, err := cache.ListAPIKeys(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 1 {
		t.Error("the owner's key was removed despite the refusal")
	}
}

func TestDeleteAPIKey_RemovesTheOwnersOwnKey(t *testing.T) {
	cache, fake := newCache(t)
	owner, err := cache.CreateUser(t.Context(), fake, "owner", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	key, err := cache.CreateAPIKey(t.Context(), fake, owner.ID, "owner-key", "hash-a", "", time.Time{})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	if err := cache.DeleteAPIKey(t.Context(), owner.ID, key.ID); err != nil {
		t.Fatalf("DeleteAPIKey: %v", err)
	}

	keys, err := cache.ListAPIKeys(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 0 {
		t.Errorf("keys = %+v, want none after deletion", keys)
	}
}

func TestTouchAPIKey_RecordsLastUsed(t *testing.T) {
	cache, fake := newCache(t)
	owner, err := cache.CreateUser(t.Context(), fake, "owner", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	key, err := cache.CreateAPIKey(t.Context(), fake, owner.ID, "owner-key", "hash-a", "", time.Time{})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if !key.LastUsedAt.IsZero() {
		t.Fatal("a freshly created key already has a last-used time")
	}

	if err := cache.TouchAPIKey(t.Context(), fake, key.ID); err != nil {
		t.Fatalf("TouchAPIKey: %v", err)
	}
	cache.FlushTouches()

	keys, err := cache.ListAPIKeys(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 1 || keys[0].LastUsedAt.IsZero() {
		t.Fatalf("keys = %+v, want LastUsedAt set after Touch", keys)
	}
}

func TestUserByAPIKeyHash_RefusesAnUnknownHash(t *testing.T) {
	cache, fake := newCache(t)
	if _, err := cache.UserByAPIKeyHash(t.Context(), fake, "no-such-hash"); !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, settings.ErrNotFound) {
		t.Fatalf("UserByAPIKeyHash for an unknown hash = %v, want ErrNotFound", err)
	}
}

func TestRevealAPIKey_ShowsTheOwnersSealedKeyOnly(t *testing.T) {
	cache, fake := newCache(t)
	cipher, err := secrets.New(testCipherKey())
	if err != nil {
		t.Fatalf("secrets.New: %v", err)
	}
	cache.EnableSecrets(cipher)
	owner, err := cache.CreateUser(t.Context(), fake, "owner", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser(owner): %v", err)
	}
	other, err := cache.CreateUser(t.Context(), fake, "other", "hash", settings.RoleUser)
	if err != nil {
		t.Fatalf("CreateUser(other): %v", err)
	}
	sealed, err := cache.CreateAPIKey(t.Context(), fake, owner.ID, "sealed", "hash-a", "mnx_plaintext", time.Time{})
	if err != nil {
		t.Fatalf("CreateAPIKey(sealed): %v", err)
	}
	hashOnly, err := cache.CreateAPIKey(t.Context(), fake, owner.ID, "hash-only", "hash-b", "", time.Time{})
	if err != nil {
		t.Fatalf("CreateAPIKey(hash-only): %v", err)
	}

	if got, err := cache.RevealAPIKey(t.Context(), owner.ID, sealed.ID); err != nil || got.Reveal() != "mnx_plaintext" {
		t.Errorf("RevealAPIKey(owner, sealed) = %q, %v; want mnx_plaintext", got.Reveal(), err)
	}
	if _, err := cache.RevealAPIKey(t.Context(), other.ID, sealed.ID); !errors.Is(err, settings.ErrNotFound) {
		t.Errorf("RevealAPIKey(other, sealed) = %v, want ErrNotFound", err)
	}
	if _, err := cache.RevealAPIKey(t.Context(), owner.ID, hashOnly.ID); !errors.Is(err, settings.ErrNotRevealable) {
		t.Errorf("RevealAPIKey(owner, hash-only) = %v, want ErrNotRevealable", err)
	}
	keys, err := cache.ListAPIKeys(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 2 || !keys[0].Revealable || keys[1].Revealable {
		t.Errorf("ListAPIKeys revealable = %+v, want sealed true, hash-only false", keys)
	}
}

func TestUserByAPIKeyHash_RefusesAnExpiredKeyAndKeepsAnUnexpiredOne(t *testing.T) {
	cache, fake := newCache(t)
	user, err := cache.CreateUser(t.Context(), fake, "avs", "hash", settings.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := cache.CreateAPIKey(t.Context(), fake, user.ID, "short", "hash-short", "", fake.Now().Add(24*time.Hour)); err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if _, err := cache.CreateAPIKey(t.Context(), fake, user.ID, "forever", "hash-forever", "", time.Time{}); err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	if _, err := cache.UserByAPIKeyHash(t.Context(), fake, "hash-short"); err != nil {
		t.Fatalf("a key before its expiry = %v, want accepted", err)
	}
	fake.Advance(25 * time.Hour)
	if _, err := cache.UserByAPIKeyHash(t.Context(), fake, "hash-short"); !errors.Is(err, settings.ErrNotFound) {
		t.Errorf("a key after its expiry = %v, want ErrNotFound", err)
	}
	if _, err := cache.UserByAPIKeyHash(t.Context(), fake, "hash-forever"); err != nil {
		t.Errorf("a key without expiry = %v, want accepted", err)
	}
}
