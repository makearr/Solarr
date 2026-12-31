package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PeerWaitReason says why a wanted item is left to a paired instance.
type PeerWaitReason string

// The reasons.
const (
	PeerAcquiring PeerWaitReason = "peer_acquiring"
	PeerPreferred PeerWaitReason = "peer_preferred"
	// PeerNoClient is left to the peer because nothing can be downloaded here.
	PeerNoClient PeerWaitReason = "peer_no_client"
)

// PeerItem is a wanted item as paired instances are asked about it: the work by its provider ids, and which of its
// parts the item is.
type PeerItem struct {
	MediaType   string
	ExternalIDs map[string]string
	MediaRef    string
	CategoryID  int64
}

// PeerFile is a file of an item and the parts of the item it holds; none for an item that is one whole.
type PeerFile struct {
	MediaObjectID int64
	FileKey
	// RootFolderID and RelPath are where it lies here.
	RootFolderID int64
	RelPath      string
	Parts        []string
	AddedAt      int64
}

// Held is what these libraries have of an item asked about by provider ids.
type Held struct {
	ItemIDs []int64
	Files   []PeerFile
}

// PeerItem describes one wanted item; false when it is gone or its work has no provider id to be asked about by.
func (p Peers) PeerItem(ctx context.Context, itemID int64) (PeerItem, bool, error) {
	queries := librarydb.New(p.store.Read())
	row, err := queries.PeerWantedItem(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return PeerItem{}, false, nil
	}
	if err != nil {
		return PeerItem{}, false, fmt.Errorf("library: peer item %d: %w", itemID, err)
	}
	raw, err := jsonList([]int64{row.WorkID})
	if err != nil {
		return PeerItem{}, false, err
	}
	ids, err := queries.ListWorkExternalIDsOfWorks(ctx, raw)
	if err != nil {
		return PeerItem{}, false, fmt.Errorf("library: peer item %d: %w", itemID, err)
	}
	item := PeerItem{MediaType: row.MediaType, ExternalIDs: map[string]string{}, MediaRef: row.MediaRef, CategoryID: row.CategoryID}
	for _, one := range ids {
		item.ExternalIDs[one.Provider] = one.ExternalID
	}
	return item, len(item.ExternalIDs) > 0, nil
}

// Held finds the item among these libraries, by any of its provider ids, and lists its files.
func (p Peers) Held(ctx context.Context, item PeerItem, categoryIDs []int64) (Held, error) {
	queries := librarydb.New(p.store.Read())
	categories, err := jsonList(categoryIDs)
	if err != nil {
		return Held{}, err
	}
	works := map[int64]bool{}
	for _, provider := range slices.Sorted(maps.Keys(item.ExternalIDs)) {
		found, err := queries.ListWorkExternalIDsByType(ctx, librarydb.ListWorkExternalIDsByTypeParams{Provider: provider, ExternalID: item.ExternalIDs[provider], MediaType: item.MediaType})
		if err != nil {
			return Held{}, fmt.Errorf("library: held: %w", err)
		}
		for _, id := range found {
			works[id] = true
		}
	}
	var held Held
	at := map[int64]int{}
	for _, work := range slices.Sorted(maps.Keys(works)) {
		items, err := queries.ListPeerItems(ctx, librarydb.ListPeerItemsParams{WorkID: work, MediaRef: item.MediaRef, CategoryIds: categories})
		if err != nil {
			return Held{}, fmt.Errorf("library: held: %w", err)
		}
		for _, itemID := range items {
			held.ItemIDs = append(held.ItemIDs, itemID)
			rows, err := queries.ListPeerItemFiles(ctx, itemID)
			if err != nil {
				return Held{}, fmt.Errorf("library: held: %w", err)
			}
			for _, row := range rows {
				index, known := at[row.ID]
				if !known {
					index = len(held.Files)
					at[row.ID] = index
					held.Files = append(held.Files, PeerFile{MediaObjectID: row.ID, FileKey: FileKey{SizeBytes: row.SizeBytes, QuickHash: row.QuickHash},
						RootFolderID: row.RootFolderID, RelPath: row.RelPath, AddedAt: row.AddedAt})
				}
				if row.MediaRef != "" && !slices.Contains(held.Files[index].Parts, row.MediaRef) {
					held.Files[index].Parts = append(held.Files[index].Parts, row.MediaRef)
				}
			}
		}
	}
	return held, nil
}

// Wait records why an item is left to a paired instance.
func (p Peers) Wait(ctx context.Context, itemID, peerID int64, reason PeerWaitReason, since int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetPeerWait(ctx, librarydb.SetPeerWaitParams{DesiredItemID: itemID, PeerID: peerID, Reason: string(reason), Since: since})
	})
	if err != nil {
		return fmt.Errorf("library: wait on peer %d for item %d: %w", peerID, itemID, err)
	}
	return nil
}

// Waiting is why an item is left to a paired instance, and to which; false when it is not.
func (p Peers) Waiting(ctx context.Context, itemID int64) (peerID int64, reason PeerWaitReason, since int64, found bool, err error) {
	row, err := librarydb.New(p.store.Read()).GetPeerWait(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", 0, false, nil
	}
	if err != nil {
		return 0, "", 0, false, fmt.Errorf("library: peer wait of item %d: %w", itemID, err)
	}
	return row.PeerID, PeerWaitReason(row.Reason), row.Since, true, nil
}

// Resume drops an item's wait; an item that has none costs a read.
func (p Peers) Resume(ctx context.Context, itemID int64) error {
	if _, _, _, waiting, err := p.Waiting(ctx, itemID); err != nil || !waiting {
		return err
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeletePeerWait(ctx, itemID)
	})
	if err != nil {
		return fmt.Errorf("library: resume item %d: %w", itemID, err)
	}
	return nil
}
