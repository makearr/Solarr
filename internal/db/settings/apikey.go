package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// Authenticated is who a credential belongs to, and which key was used, so the
// key's last-used timestamp can be updated without a second lookup.
type Authenticated struct {
	User     User
	APIKeyID int64
}

// UserByAPIKeyHash resolves an API key to its owner; an expired key is not found.
func (c *Cache) UserByAPIKeyHash(ctx context.Context, cl clock.Clock, keyHash string) (Authenticated, error) {
	row, err := c.queries.GetUserByAPIKeyHash(ctx, settingsdb.GetUserByAPIKeyHashParams{
		KeyHash: keyHash, Now: sql.NullInt64{Int64: cl.Now().Unix(), Valid: true},
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Authenticated{}, fmt.Errorf("%w: no such api key", ErrNotFound)
	}
	if err != nil {
		return Authenticated{}, fmt.Errorf("settings: look up api key: %w", err)
	}

	return Authenticated{
		User: userFromRow(row.ID, row.Username, row.PasswordHash, row.Role, row.CreatedAt,
			row.UiTier, row.UiTierDefault, row.UiTierMax, row.NewLibraryPermission, row.AutoApprove, row.MaxAge),
		APIKeyID: row.KeyID,
	}, nil
}

// CreateAPIKey stores a key's hash against a user, and the key itself sealed so it can be
// shown again; a zero key, or no cipher, stores the hash alone. A zero expires is a key that never ends.
func (c *Cache) CreateAPIKey(ctx context.Context, cl clock.Clock, userID int64,
	name, keyHash string, key secrets.Secret, expires time.Time) (APIKey, error) {
	if _, found := c.Snapshot().User(userID); !found {
		return APIKey{}, fmt.Errorf("%w: user %d", ErrNotFound, userID)
	}
	var sealed []byte
	if !key.IsZero() && c.cipher != nil {
		var err error
		if sealed, err = c.cipher.Seal(key); err != nil {
			return APIKey{}, fmt.Errorf("settings: seal api key %q: %w", name, err)
		}
	}

	var created settingsdb.ApiKey
	err := c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		row, err := c.queries.WithTx(tx).CreateAPIKey(ctx, settingsdb.CreateAPIKeyParams{
			UserID: userID, Name: name, KeyHash: keyHash, CreatedAt: cl.Now().Unix(), KeySealed: sealed,
			ExpiresAt: unixOrNull(expires),
		})
		created = row
		return err
	})
	if err != nil {
		return APIKey{}, fmt.Errorf("settings: create api key %q: %w", name, err)
	}
	return APIKey{
		ID: created.ID, UserID: created.UserID, Name: created.Name,
		CreatedAt: time.Unix(created.CreatedAt, 0).UTC(), Revealable: len(created.KeySealed) > 0,
		ExpiresAt: unixOrZero(created.ExpiresAt),
	}, nil
}

// apiKeyTouchEvery is how often one key's last use is written: a dashboard polling with a key costs a write every
// few minutes, not one per poll.
const apiKeyTouchEvery = 5 * time.Minute

// TouchAPIKey records that a key was used. At most one write per key per apiKeyTouchEvery, made off the request's path,
// so authenticating never waits for the settings writer.
func (c *Cache) TouchAPIKey(ctx context.Context, cl clock.Clock, keyID int64) error {
	now := cl.Now()
	c.touchMu.Lock()
	if last, found := c.touched[keyID]; found && now.Sub(last) < apiKeyTouchEvery {
		c.touchMu.Unlock()
		return nil
	}
	if c.touched == nil {
		c.touched = map[int64]time.Time{}
	}
	c.touched[keyID] = now
	c.touchMu.Unlock()

	c.touching.Add(1)
	go func() {
		defer c.touching.Done()
		err := c.store.Write(context.WithoutCancel(ctx), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			return c.queries.WithTx(tx).TouchAPIKey(ctx, settingsdb.TouchAPIKeyParams{
				LastUsedAt: sql.NullInt64{Int64: now.Unix(), Valid: true},
				ID:         keyID,
			})
		})
		if err != nil {
			// Only a write that landed holds the throttle; a newer marker is some other attempt's and stays.
			c.touchMu.Lock()
			if c.touched[keyID].Equal(now) {
				delete(c.touched, keyID)
			}
			c.touchMu.Unlock()
			if c.logger != nil {
				c.logger.Debug("could not record api key use", "key", keyID, "error", err)
			}
		}
	}()
	return nil
}

// FlushTouches waits for the last-used writes still running.
func (c *Cache) FlushTouches() { c.touching.Wait() }

// ListAPIKeys returns a user's keys, without their hashes.
func (c *Cache) ListAPIKeys(ctx context.Context, userID int64) ([]APIKey, error) {
	rows, err := c.queries.ListAPIKeysForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("settings: list api keys for %d: %w", userID, err)
	}
	keys := make([]APIKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, APIKey{
			ID: row.ID, UserID: row.UserID, Name: row.Name,
			CreatedAt:  time.Unix(row.CreatedAt, 0).UTC(),
			LastUsedAt: unixOrZero(row.LastUsedAt),
			ExpiresAt:  unixOrZero(row.ExpiresAt),
			Revealable: len(row.KeySealed) > 0,
		})
	}
	return keys, nil
}

// RevealAPIKey answers one of userID's keys in plaintext: ErrNotFound for someone else's,
// ErrNotRevealable for a key stored as a hash alone.
func (c *Cache) RevealAPIKey(ctx context.Context, userID, keyID int64) (secrets.Secret, error) {
	rows, err := c.queries.ListAPIKeysForUser(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("settings: list api keys for %d: %w", userID, err)
	}
	for _, row := range rows {
		if row.ID != keyID {
			continue
		}
		if len(row.KeySealed) == 0 {
			return "", fmt.Errorf("%w: api key %d", ErrNotRevealable, keyID)
		}
		if c.cipher == nil {
			return "", ErrSecretsUnavailable
		}
		key, err := c.cipher.Open(row.KeySealed)
		if err != nil {
			return "", fmt.Errorf("settings: open api key %d: %w", keyID, err)
		}
		return key, nil
	}
	return "", fmt.Errorf("%w: api key %d", ErrNotFound, keyID)
}

// DeleteAPIKey refuses (ErrNotFound, ADR-27 hidden = 404) unless the key belongs to userID, because the query deletes by bare id.
func (c *Cache) DeleteAPIKey(ctx context.Context, userID, keyID int64) error {
	keys, err := c.ListAPIKeys(ctx, userID)
	if err != nil {
		return err
	}
	owned := false
	for _, key := range keys {
		if key.ID == keyID {
			owned = true
			break
		}
	}
	if !owned {
		return fmt.Errorf("%w: api key %d", ErrNotFound, keyID)
	}

	err = c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return c.queries.WithTx(tx).DeleteAPIKey(ctx, keyID)
	})
	if err != nil {
		return fmt.Errorf("settings: delete api key %d: %w", keyID, err)
	}
	return nil
}

func unixOrZero(value sql.NullInt64) time.Time {
	if !value.Valid {
		return time.Time{}
	}
	return time.Unix(value.Int64, 0).UTC()
}

func unixOrNull(value time.Time) sql.NullInt64 {
	if value.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: value.Unix(), Valid: true}
}
