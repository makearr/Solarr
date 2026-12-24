package settings

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// KeyAcoustIDAPIKey is the AcoustID client key, sealed before it is stored
// (ADR-14: a credential is never written in the clear, even into settings.db).
// Advanced tier: identification works without it, just with one fewer rung.
const KeyAcoustIDAPIKey = "metadata.acoustid.api_key"

// KeyAcoustIDUserKey is the account's own AcoustID key, which lookups need beside the application key from 2027-01-01.
const KeyAcoustIDUserKey = "metadata.acoustid.user_key"

// AcoustIDConfigured reports whether a key has been stored, without opening it.
// The interface needs to say "disabled: no key" without handling the key
// itself, and a screen asking for one should not decrypt it to render.
func (s *Snapshot) AcoustIDConfigured() bool { return s.policy[KeyAcoustIDAPIKey] != "" }

// AcoustIDAPIKey opens the stored key; empty means disabled (D12), and it reads the in-memory snapshot so it needs no context.
func (c *Cache) AcoustIDAPIKey() (secrets.Secret, error) {
	return c.openSealedPolicy(KeyAcoustIDAPIKey)
}

// AcoustIDUserKeyStored reports whether a user key is stored, without opening it.
func (s *Snapshot) AcoustIDUserKeyStored() bool { return s.policy[KeyAcoustIDUserKey] != "" }

// AcoustIDUserKey opens the stored user key; empty when none is stored.
func (c *Cache) AcoustIDUserKey() (secrets.Secret, error) {
	return c.openSealedPolicy(KeyAcoustIDUserKey)
}

// SetAcoustIDUserKey stores the user key sealed, or clears it.
func (c *Cache) SetAcoustIDUserKey(ctx context.Context, cl clock.Clock, key secrets.Secret) error {
	return c.setSealedPolicy(ctx, cl, KeyAcoustIDUserKey, key)
}

// openSealedPolicy opens a key stored sealed; empty when none is set.
func (c *Cache) openSealedPolicy(policyKey string) (secrets.Secret, error) {
	sealed := c.Snapshot().policy[policyKey]
	if sealed == "" {
		return "", nil
	}
	if c.cipher == nil {
		return "", ErrSecretsUnavailable
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", fmt.Errorf("settings: decode %s: %w", policyKey, err)
	}
	opened, err := c.cipher.Open(raw)
	if err != nil {
		return "", fmt.Errorf("settings: open %s: %w", policyKey, err)
	}
	return opened, nil
}

// setSealedPolicy stores a key sealed, or clears it when given an empty one.
func (c *Cache) setSealedPolicy(ctx context.Context, cl clock.Clock, policyKey string, key secrets.Secret) error {
	if key == "" {
		return c.setPolicy(ctx, cl, policyKey, "")
	}
	if c.cipher == nil {
		return ErrSecretsUnavailable
	}
	stored, err := sealedForStorage(c.cipher, key)
	if err != nil {
		return err
	}
	return c.setPolicy(ctx, cl, policyKey, stored)
}

// sealedForStorage is what actually lands in instance_setting: the cipher's
// bytes, base64'd because the column holds text. Named rather than inlined so
// "the key is never stored in the clear" is a property something can assert.
func sealedForStorage(cipher *secrets.Cipher, key secrets.Secret) (string, error) {
	sealed, err := cipher.Seal(key)
	if err != nil {
		return "", fmt.Errorf("settings: seal api key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}
