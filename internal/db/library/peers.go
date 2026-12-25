package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// Peers is what the library keeps about paired instances.
type Peers struct{ store *store.Store }

// NewPeers builds it over an open library.
func NewPeers(opened *store.Store) Peers { return Peers{store: opened} }

// Forget drops everything about one paired instance, a chunk per write.
func (p Peers) Forget(ctx context.Context, peerID int64) error {
	for {
		var removed int64
		err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			var err error
			removed, err = librarydb.New(tx).DeletePeerWorks(ctx, librarydb.DeletePeerWorksParams{PeerID: peerID, Page: changeChunk})
			return err
		})
		if err != nil {
			return fmt.Errorf("library: forget peer %d: %w", peerID, err)
		}
		if removed < changeChunk {
			return nil
		}
	}
}
