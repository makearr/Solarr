package settings

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
)

// HashStamp digests a password hash, so a change is seen without the hash being kept twice.
func HashStamp(passwordHash string) string { return sessionStampOf(passwordHash) }

// PeerAccount is what the last user sync saw of one account of a peer.
type PeerAccount struct {
	PeerID, PeerUserID int64
	// UserID is the account here; 0 once it was deleted.
	UserID int64
	// Created says the sync made the account.
	Created                           bool
	TheirHash, TheirRole, TheirAccess string
	OurHash, OurRole, OurAccess       string
	// OfferedRole waits for an administrator here.
	OfferedRole Role
}

// PeerAccounts reads what is kept of a peer's accounts.
func (c *Cache) PeerAccounts(ctx context.Context, peerID int64) ([]PeerAccount, error) {
	rows, err := c.queries.ListPeerAccounts(ctx, peerID)
	if err != nil {
		return nil, fmt.Errorf("settings: list accounts of peer %d: %w", peerID, err)
	}
	accounts := make([]PeerAccount, 0, len(rows))
	for _, row := range rows {
		accounts = append(accounts, PeerAccount{
			PeerID: row.PeerID, PeerUserID: row.PeerUserID, UserID: row.UserID.Int64, Created: row.Created != 0,
			TheirHash: row.TheirHash, TheirRole: row.TheirRole, TheirAccess: row.TheirAccess,
			OurHash: row.OurHash, OurRole: row.OurRole, OurAccess: row.OurAccess, OfferedRole: Role(row.OfferedRole),
		})
	}
	return accounts, nil
}

// SetPeerAccount stores one.
func (c *Cache) SetPeerAccount(ctx context.Context, account PeerAccount) error {
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerAccount(ctx, settingsdb.SetPeerAccountParams{
			PeerID: account.PeerID, PeerUserID: account.PeerUserID, UserID: sql.NullInt64{Int64: account.UserID, Valid: account.UserID != 0},
			Created: boolToInt(account.Created), TheirHash: account.TheirHash, TheirRole: account.TheirRole, TheirAccess: account.TheirAccess,
			OurHash: account.OurHash, OurRole: account.OurRole, OurAccess: account.OurAccess, OfferedRole: string(account.OfferedRole),
		})
	})
	if err != nil {
		return fmt.Errorf("settings: store an account of peer %d: %w", account.PeerID, err)
	}
	return nil
}
