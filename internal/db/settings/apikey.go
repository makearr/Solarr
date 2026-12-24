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
	Purpose  KeyPurpose
}

// UserByAPIKeyHash resolves an API key to its owner; a deactivated or expired key is not found.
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
		Purpose:  KeyPurpose(row.KeyPurpose),
	}, nil
}

// NewAPIKey is a key to be stored. A zero Expires never ends, an empty Purpose is KeyFull.
type NewAPIKey struct {
	UserID  int64
	Name    string
	Hash    string
	Key     secrets.Secret
	Expires time.Time
	Purpose KeyPurpose
	// CreatedBy is the administrator making it for somebody else; zero for the account's own.
	CreatedBy int64
}

// CreateAPIKey stores a key's hash against a user, and the key itself sealed so it can be
// shown again; a zero key, or no cipher, stores the hash alone.
func (c *Cache) CreateAPIKey(ctx context.Context, cl clock.Clock, key NewAPIKey) (APIKey, error) {
	if _, found := c.Snapshot().User(key.UserID); !found {
		return APIKey{}, fmt.Errorf("%w: user %d", ErrNotFound, key.UserID)
	}
	if key.Purpose == "" {
		key.Purpose = KeyFull
	}
	var sealed []byte
	if !key.Key.IsZero() && c.cipher != nil {
		var err error
		if sealed, err = c.cipher.Seal(key.Key); err != nil {
			return APIKey{}, fmt.Errorf("settings: seal api key %q: %w", key.Name, err)
		}
	}

	var created settingsdb.ApiKey
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		row, err := queries.CreateAPIKey(ctx, settingsdb.CreateAPIKeyParams{
			UserID: key.UserID, Name: key.Name, KeyHash: key.Hash, CreatedAt: cl.Now().Unix(), KeySealed: sealed,
			ExpiresAt: unixOrNull(key.Expires), Purpose: string(key.Purpose),
			CreatedBy: sql.NullInt64{Int64: key.CreatedBy, Valid: key.CreatedBy != 0},
		})
		created = row
		return err
	})
	if err != nil {
		return APIKey{}, fmt.Errorf("settings: create api key %q: %w", key.Name, err)
	}
	return apiKeyFromRow(created), nil
}

func apiKeyFromRow(row settingsdb.ApiKey) APIKey {
	return APIKey{
		ID: row.ID, UserID: row.UserID, Name: row.Name,
		CreatedAt:  time.Unix(row.CreatedAt, 0).UTC(),
		LastUsedAt: unixOrZero(row.LastUsedAt),
		ExpiresAt:  unixOrZero(row.ExpiresAt),
		Revealable: len(row.KeySealed) > 0,
		DisabledAt: unixOrZero(row.DisabledAt),
		Purpose:    KeyPurpose(row.Purpose),
		CreatedBy:  row.CreatedBy.Int64,
	}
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
		keys = append(keys, apiKeyFromRow(row))
	}
	return keys, nil
}

// apiKeyOf is one of userID's keys, ErrNotFound for anybody else's (ADR-27: hidden = 404).
func (c *Cache) apiKeyOf(ctx context.Context, userID, keyID int64) (APIKey, error) {
	keys, err := c.ListAPIKeys(ctx, userID)
	if err != nil {
		return APIKey{}, err
	}
	for _, key := range keys {
		if key.ID == keyID {
			return key, nil
		}
	}
	return APIKey{}, fmt.Errorf("%w: api key %d", ErrNotFound, keyID)
}

// SetAPIKeyActive deactivates or reactivates one of userID's keys; reactivating a key that is not deactivated is ErrNotDeactivated.
func (c *Cache) SetAPIKeyActive(ctx context.Context, cl clock.Clock, userID, keyID int64, active bool) (APIKey, error) {
	key, err := c.apiKeyOf(ctx, userID, keyID)
	if err != nil {
		return APIKey{}, err
	}
	switch {
	case active && key.DisabledAt.IsZero():
		return APIKey{}, fmt.Errorf("%w: api key %d", ErrNotDeactivated, keyID)
	case !active && !key.DisabledAt.IsZero():
		return key, nil
	}
	var at time.Time
	if !active {
		at = cl.Now()
	}
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetAPIKeyDisabled(ctx, settingsdb.SetAPIKeyDisabledParams{DisabledAt: unixOrNull(at), ID: keyID})
	})
	if err != nil {
		return APIKey{}, fmt.Errorf("settings: switch api key %d: %w", keyID, err)
	}
	return c.apiKeyOf(ctx, userID, keyID)
}

// APIKeyChange is what an edit of a key sets; a nil field stays, a zero Expires is never.
type APIKeyChange struct {
	Name    *string
	Expires *time.Time
}

// UpdateAPIKey renames one of userID's keys or moves its expiry.
func (c *Cache) UpdateAPIKey(ctx context.Context, userID, keyID int64, change APIKeyChange) (APIKey, error) {
	key, err := c.apiKeyOf(ctx, userID, keyID)
	if err != nil {
		return APIKey{}, err
	}
	if change.Name != nil {
		key.Name = *change.Name
	}
	if change.Expires != nil {
		key.ExpiresAt = *change.Expires
	}
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateAPIKey(ctx, settingsdb.UpdateAPIKeyParams{Name: key.Name, ExpiresAt: unixOrNull(key.ExpiresAt), ID: keyID})
	})
	if err != nil {
		return APIKey{}, fmt.Errorf("settings: update api key %d: %w", keyID, err)
	}
	return c.apiKeyOf(ctx, userID, keyID)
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

// DeleteAPIKey refuses (ErrNotFound) unless the key belongs to userID, because the query deletes by bare id.
func (c *Cache) DeleteAPIKey(ctx context.Context, userID, keyID int64) error {
	if _, err := c.apiKeyOf(ctx, userID, keyID); err != nil {
		return err
	}
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteAPIKey(ctx, keyID)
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
