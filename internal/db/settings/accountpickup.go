package settings

import (
	"context"
	"fmt"
)

// PickUpAccounts reloads when the stored accounts are not the ones held: `solarr user add` writes them from another process.
func (c *Cache) PickUpAccounts(ctx context.Context) error {
	stored, err := c.queries.AccountsStamp(ctx)
	if err != nil {
		return fmt.Errorf("settings: read accounts: %w", err)
	}
	held := c.Snapshot().Users()
	newest := int64(0)
	for _, user := range held {
		newest = max(newest, user.ID)
	}
	if stored.Accounts == int64(len(held)) && stored.Newest == newest {
		return nil
	}
	return c.Reload(ctx)
}

// Account is the account of a name, one another process added included.
func (c *Cache) Account(ctx context.Context, username string) (User, bool) {
	if user, found := c.Snapshot().UserByUsername(username); found {
		return user, true
	}
	if err := c.PickUpAccounts(ctx); err != nil {
		c.logger.Warn("accounts not re-read", "error", err)
		return User{}, false
	}
	return c.Snapshot().UserByUsername(username)
}
