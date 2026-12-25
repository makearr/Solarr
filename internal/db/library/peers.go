package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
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

// Sample is up to n files of a root, as a paired instance looks for them on its side.
func (p Peers) Sample(ctx context.Context, rootFolderID int64, n int) ([]pathmatch.Sample, error) {
	return Physical(p).SampleFilesForRoot(ctx, rootFolderID, n)
}

// WorkCount is how many works a library holds or wants.
func (p Peers) WorkCount(ctx context.Context, categoryID int64) (int64, error) {
	count, err := librarydb.New(p.store.Read()).CountLibraryWorks(ctx, categoryID)
	if err != nil {
		return 0, fmt.Errorf("library: count library %d: %w", categoryID, err)
	}
	return count, nil
}

// SampleWorks is the external ids of up to n works of a library, spread from the oldest to the newest.
func (p Peers) SampleWorks(ctx context.Context, categoryID int64, n int) ([]map[string]string, error) {
	queries := librarydb.New(p.store.Read())
	ids, err := queries.ListLibraryWorkIDs(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: sample library %d: %w", categoryID, err)
	}
	if len(ids) > n {
		spread := make([]int64, n)
		for at := range n {
			spread[at] = ids[at*len(ids)/n]
		}
		ids = spread
	}
	raw, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	rows, err := queries.ListWorkExternalIDsOfWorks(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("library: sample library %d: %w", categoryID, err)
	}
	var works []map[string]string
	last := int64(0)
	for _, row := range rows {
		if row.WorkID != last {
			works, last = append(works, map[string]string{}), row.WorkID
		}
		works[len(works)-1][row.Provider] = row.ExternalID
	}
	return works, nil
}

// LibrariesHolding answers, per set of external ids, the libraries here that hold or want that work.
func (p Peers) LibrariesHolding(ctx context.Context, works []map[string]string) ([][]int64, error) {
	queries := librarydb.New(p.store.Read())
	asked := map[string][]string{}
	for _, ids := range works {
		for provider, external := range ids {
			asked[provider] = append(asked[provider], external)
		}
	}
	found := map[[2]string]int64{}
	var workIDs []int64
	for provider, externals := range asked {
		raw, err := json.Marshal(externals)
		if err != nil {
			return nil, fmt.Errorf("library: find works: %w", err)
		}
		rows, err := queries.ListWorkIDsByExternalIDs(ctx, librarydb.ListWorkIDsByExternalIDsParams{Provider: provider, ExternalIds: string(raw)})
		if err != nil {
			return nil, fmt.Errorf("library: find works: %w", err)
		}
		for _, row := range rows {
			found[[2]string{provider, row.ExternalID}] = row.WorkID
			workIDs = append(workIDs, row.WorkID)
		}
	}
	raw, err := jsonList(workIDs)
	if err != nil {
		return nil, err
	}
	rows, err := queries.ListLibrariesOfWorks(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("library: find libraries: %w", err)
	}
	of := map[int64][]int64{}
	for _, row := range rows {
		of[row.WorkID] = append(of[row.WorkID], row.CategoryID)
	}
	holding := make([][]int64, len(works))
	for at, ids := range works {
		for provider, external := range ids {
			for _, category := range of[found[[2]string{provider, external}]] {
				if !slices.Contains(holding[at], category) {
					holding[at] = append(holding[at], category)
				}
			}
		}
		slices.Sort(holding[at])
	}
	return holding, nil
}
