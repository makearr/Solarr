package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PeerFetchState is where a file being fetched from a paired instance stands.
type PeerFetchState string

// The states: still to be brought, handed to the import, in the item, or given up.
const (
	PeerFetchWanted    PeerFetchState = "wanted"
	PeerFetchImporting PeerFetchState = "importing"
	PeerFetchDone      PeerFetchState = "done"
	PeerFetchFailed    PeerFetchState = "failed"
)

// PeerFetch is one file a wanted item is being given from a paired instance.
type PeerFetch struct {
	ID, ItemID, PeerID, PeerMediaObjectID, PeerRootID int64
	RelPath                                           string
	FileKey
	State     PeerFetchState
	Attempts  int64
	LastError string
	CreatedAt int64
	Problem   PeerProblem
}

// ItemFiles is what an item holds now.
func (p Peers) ItemFiles(ctx context.Context, itemID int64) ([]PeerFile, error) {
	rows, err := librarydb.New(p.store.Read()).ListPeerItemFiles(ctx, itemID)
	if err != nil {
		return nil, fmt.Errorf("library: files of item %d: %w", itemID, err)
	}
	var files []PeerFile
	at := map[int64]int{}
	for _, row := range rows {
		index, known := at[row.ID]
		if !known {
			index = len(files)
			at[row.ID] = index
			files = append(files, PeerFile{MediaObjectID: row.ID, FileKey: FileKey{SizeBytes: row.SizeBytes, QuickHash: row.QuickHash},
				RootFolderID: row.RootFolderID, RelPath: row.RelPath, AddedAt: row.AddedAt})
		}
		if row.MediaRef != "" {
			files[index].Parts = append(files[index].Parts, row.MediaRef)
		}
	}
	return files, nil
}

// Want records files to fetch for an item; one already recorded for the same bytes is left as it is.
func (p Peers) Want(ctx context.Context, itemID, peerID int64, files []PeerFile, at int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, file := range files {
			if err := queries.DeleteReplacedPeerFetches(ctx, librarydb.DeleteReplacedPeerFetchesParams{
				DesiredItemID: itemID, PeerID: peerID, PeerMediaObjectID: file.MediaObjectID, SizeBytes: file.SizeBytes, QuickHash: file.QuickHash,
			}); err != nil {
				return err
			}
			if err := queries.InsertPeerFetch(ctx, librarydb.InsertPeerFetchParams{
				DesiredItemID: itemID, PeerID: peerID, PeerMediaObjectID: file.MediaObjectID, PeerRootID: file.RootFolderID,
				RelPath: file.RelPath, SizeBytes: file.SizeBytes, QuickHash: file.QuickHash, At: at,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: want files for item %d: %w", itemID, err)
	}
	return nil
}

// Fetches lists what was fetched or is to be fetched for an item.
func (p Peers) Fetches(ctx context.Context, itemID int64) ([]PeerFetch, error) {
	rows, err := librarydb.New(p.store.Read()).ListPeerFetches(ctx, itemID)
	if err != nil {
		return nil, fmt.Errorf("library: fetches of item %d: %w", itemID, err)
	}
	return peerFetches(rows), nil
}

// OpenFetches lists the oldest files on their way from paired instances, and those given up since.
func (p Peers) OpenFetches(ctx context.Context, failedSince, limit int64) ([]PeerFetch, error) {
	rows, err := librarydb.New(p.store.Read()).ListOpenPeerFetches(ctx, librarydb.ListOpenPeerFetchesParams{FailedSince: failedSince, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("library: open fetches: %w", err)
	}
	return peerFetches(rows), nil
}

func peerFetches(rows []librarydb.PeerFetch) []PeerFetch {
	fetches := make([]PeerFetch, len(rows))
	for at, row := range rows {
		fetches[at] = PeerFetch{ID: row.ID, ItemID: row.DesiredItemID, PeerID: row.PeerID, PeerMediaObjectID: row.PeerMediaObjectID,
			PeerRootID: row.PeerRootID, RelPath: row.RelPath, FileKey: FileKey{SizeBytes: row.SizeBytes, QuickHash: row.QuickHash},
			State: PeerFetchState(row.State), Attempts: row.Attempts, LastError: row.LastError, CreatedAt: row.CreatedAt, Problem: PeerProblem(row.Problem)}
	}
	return fetches
}

// ImportingItems pages the items with a fetched file the import has not yet placed or refused.
func (p Peers) ImportingItems(ctx context.Context, afterID, limit int64) ([]int64, error) {
	ids, err := librarydb.New(p.store.Read()).ListItemsWithImportingFetches(ctx, librarydb.ListItemsWithImportingFetchesParams{AfterID: afterID, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("library: importing fetches: %w", err)
	}
	return ids, nil
}

// SetFetch moves one fetch on; tried counts an attempt, and cause says why it did not succeed.
func (p Peers) SetFetch(ctx context.Context, id int64, state PeerFetchState, tried bool, cause string, at int64) error {
	count := int64(0)
	if tried {
		count = 1
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetPeerFetchState(ctx, librarydb.SetPeerFetchStateParams{State: string(state), Tried: count, LastError: cause, At: at, ID: id})
	})
	if err != nil {
		return fmt.Errorf("library: set fetch %d: %w", id, err)
	}
	return nil
}

// PeerProblem is the kind of thing that went wrong with a fetch; empty when none is known.
type PeerProblem string

// Why a fetch failed: the other side no longer has or cannot read the file, was away, sent it damaged or does not share it,
// or the import here refused it or broke down.
const (
	PeerFileGone      PeerProblem = "gone"
	PeerAway          PeerProblem = "away"
	PeerFileDamaged   PeerProblem = "damaged"
	PeerNotShared     PeerProblem = "not_shared"
	PeerImportRefused PeerProblem = "refused"
	PeerImportBroke   PeerProblem = "broken"
)

// SetProblem records the kind of a fetch's last failure, after the state that carries its text.
func (p Peers) SetProblem(ctx context.Context, id int64, problem PeerProblem) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetPeerFetchProblem(ctx, librarydb.SetPeerFetchProblemParams{Problem: string(problem), ID: id})
	})
	if err != nil {
		return fmt.Errorf("library: problem of fetch %d: %w", id, err)
	}
	return nil
}

// FailHold says when a failed fetch may be tried again: from RetryAt after a broken transfer, or by a version other than
// RefusedBy after the import refused the file.
type FailHold struct {
	RetryAt   int64
	RefusedBy string
}

// Fail gives a fetch up for now.
func (p Peers) Fail(ctx context.Context, id int64, tried bool, cause string, hold FailHold, at int64) error {
	count := int64(0)
	if tried {
		count = 1
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).FailPeerFetch(ctx, librarydb.FailPeerFetchParams{
			Tried: count, LastError: cause, At: at, RetryAt: hold.RetryAt, RefusedBy: hold.RefusedBy, ID: id,
		})
	})
	if err != nil {
		return fmt.Errorf("library: fail fetch %d: %w", id, err)
	}
	return nil
}

// FailedFetch names a fetch given up and the item it is for.
type FailedFetch struct{ ID, ItemID int64 }

// DueFetches pages the failed fetches whose time has come, for this version.
func (p Peers) DueFetches(ctx context.Context, afterID, now int64, version string, limit int64) ([]FailedFetch, error) {
	rows, err := librarydb.New(p.store.Read()).ListDuePeerFetches(ctx, librarydb.ListDuePeerFetchesParams{AfterID: afterID, Now: now, Version: version, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("library: due fetches: %w", err)
	}
	out := make([]FailedFetch, len(rows))
	for at, row := range rows {
		out[at] = FailedFetch{ID: row.ID, ItemID: row.DesiredItemID}
	}
	return out, nil
}

// FailedFetches pages every failed fetch, or only the one named when only is not 0.
func (p Peers) FailedFetches(ctx context.Context, afterID, only, limit int64) ([]FailedFetch, error) {
	rows, err := librarydb.New(p.store.Read()).ListFailedPeerFetches(ctx, librarydb.ListFailedPeerFetchesParams{AfterID: afterID, Only: only, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("library: failed fetches: %w", err)
	}
	out := make([]FailedFetch, len(rows))
	for at, row := range rows {
		out[at] = FailedFetch{ID: row.ID, ItemID: row.DesiredItemID}
	}
	return out, nil
}

// Retry wants a failed fetch again; afresh starts its count of tries over.
func (p Peers) Retry(ctx context.Context, id int64, afresh bool, at int64) error {
	start := int64(0)
	if afresh {
		start = 1
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).RetryPeerFetch(ctx, librarydb.RetryPeerFetchParams{Afresh: start, At: at, ID: id})
	})
	if err != nil {
		return fmt.Errorf("library: retry fetch %d: %w", id, err)
	}
	return nil
}
