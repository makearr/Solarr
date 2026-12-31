package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// Cold is what cold storage reads and writes: which parts stay with the paired instance, and which works stay here.
type Cold struct{ store *store.Store }

// NewCold builds it.
func NewCold(s *store.Store) Cold { return Cold{store: s} }

// ColdFile is one present file of a work's part.
type ColdFile struct {
	ItemID, MediaObjectID, Size, AddedAt, RootFolderID int64
	Ref, QuickHash, RelPath                            string
	Monitored                                          bool
}

// ColdPart is one part whose file stays with the paired instance.
type ColdPart struct {
	ItemID        int64
	Ref           string
	Size, AddedAt int64
	WasMonitored  bool
}

// ColdWatch is what anyone watched of a work's part; part 0 is the whole work.
type ColdWatch struct {
	PartID          int64
	Played, Started bool
	LastPlayed      int64
}

// ColdPiece is one part of a work in its order.
type ColdPiece struct {
	ID        int64
	Ref, Sort string
	Monitored bool
}

// ColdWork is everything about one work that decides what of it is hot.
type ColdWork struct {
	Files  []ColdFile
	Cold   []ColdPart
	Watch  []ColdWatch
	Pieces []ColdPiece
	Pinned bool
}

// Works pages the works with items in a category.
func (c Cold) Works(ctx context.Context, categoryID, after, limit int64) ([]int64, error) {
	ids, err := librarydb.New(c.store.Read()).ListColdWorks(ctx, librarydb.ListColdWorksParams{CategoryID: categoryID, AfterID: after, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("library: works of category %d: %w", categoryID, err)
	}
	return ids, nil
}

// Work reads one work of a category.
func (c Cold) Work(ctx context.Context, categoryID, workID int64) (ColdWork, error) {
	queries := librarydb.New(c.store.Read())
	var work ColdWork
	files, err := queries.ListColdFiles(ctx, librarydb.ListColdFilesParams{WorkID: workID, CategoryID: categoryID})
	if err != nil {
		return work, fmt.Errorf("library: files of work %d: %w", workID, err)
	}
	for _, row := range files {
		work.Files = append(work.Files, ColdFile{ItemID: row.ItemID, MediaObjectID: row.MediaObjectID, Size: row.SizeBytes, AddedAt: row.AddedAt,
			RootFolderID: row.RootFolderID, Ref: row.MediaRef, QuickHash: row.QuickHash, RelPath: row.RelPath, Monitored: row.Monitored != 0})
	}
	cold, err := queries.ListColdParts(ctx, librarydb.ListColdPartsParams{WorkID: workID, CategoryID: categoryID})
	if err != nil {
		return work, fmt.Errorf("library: cold parts of work %d: %w", workID, err)
	}
	for _, row := range cold {
		work.Cold = append(work.Cold, ColdPart{ItemID: row.DesiredItemID, Ref: row.MediaRef, Size: row.SizeBytes, AddedAt: row.AddedAt, WasMonitored: row.WasMonitored != 0})
	}
	watch, err := queries.ListColdWatch(ctx, workID)
	if err != nil {
		return work, fmt.Errorf("library: watch state of work %d: %w", workID, err)
	}
	for _, row := range watch {
		work.Watch = append(work.Watch, ColdWatch{PartID: row.PartID, Played: row.Played != 0, Started: row.Started != 0, LastPlayed: row.LastPlayedAt})
	}
	parts, err := queries.ListWorkParts(ctx, workID)
	if err != nil {
		return work, fmt.Errorf("library: parts of work %d: %w", workID, err)
	}
	for _, row := range parts {
		work.Pieces = append(work.Pieces, ColdPiece{ID: row.ID, Ref: row.MediaRef, Sort: row.SortKey, Monitored: row.Monitored != 0})
	}
	work.Pinned, err = c.Pinned(ctx, workID)
	return work, err
}

// Pinned says whether a work stays here.
func (c Cold) Pinned(ctx context.Context, workID int64) (bool, error) {
	count, err := librarydb.New(c.store.Read()).CountColdPin(ctx, workID)
	if err != nil {
		return false, fmt.Errorf("library: pin of work %d: %w", workID, err)
	}
	return count > 0, nil
}

// SetPinned keeps a work here, or lets the rules decide again.
func (c Cold) SetPinned(ctx context.Context, workID int64, pinned bool) error {
	err := c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		if pinned {
			return librarydb.New(tx).InsertColdPin(ctx, workID)
		}
		return librarydb.New(tx).DeleteColdPin(ctx, workID)
	})
	if err != nil {
		return fmt.Errorf("library: pin work %d: %w", workID, err)
	}
	return nil
}

// Leave records parts whose files went as staying with the paired instance; what was fetched of them before is forgotten.
func (c Cold) Leave(ctx context.Context, parts []ColdPart, now int64) error {
	return c.record(ctx, parts, now, true)
}

// Record records parts that never arrived as staying with the paired instance; a transfer of the item goes on.
func (c Cold) Record(ctx context.Context, parts []ColdPart, now int64) error {
	return c.record(ctx, parts, now, false)
}

func (c Cold) record(ctx context.Context, parts []ColdPart, now int64, gone bool) error {
	err := c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, part := range parts {
			if gone {
				if err := queries.ForgetColdFetches(ctx, part.ItemID); err != nil {
					return err
				}
			}
			if err := queries.InsertColdPart(ctx, librarydb.InsertColdPartParams{DesiredItemID: part.ItemID, MediaRef: part.Ref,
				SizeBytes: part.Size, AddedAt: part.AddedAt, WasMonitored: boolToInt(part.WasMonitored), LeftAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: record cold parts: %w", err)
	}
	return nil
}

// Back forgets that a part stays with the paired instance.
func (c Cold) Back(ctx context.Context, itemID int64, ref string) error {
	err := c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteColdPart(ctx, librarydb.DeleteColdPartParams{DesiredItemID: itemID, MediaRef: ref})
	})
	if err != nil {
		return fmt.Errorf("library: bring back a part of item %d: %w", itemID, err)
	}
	return nil
}

// Is says whether anything of an item stays with the paired instance.
func (c Cold) Is(ctx context.Context, itemID int64) (bool, error) {
	count, err := librarydb.New(c.store.Read()).CountColdParts(ctx, itemID)
	if err != nil {
		return false, fmt.Errorf("library: cold parts of item %d: %w", itemID, err)
	}
	return count > 0, nil
}

// Converting says whether a file is being converted or swapped for its conversion.
func (c Cold) Converting(ctx context.Context, mediaObjectID int64) (bool, error) {
	count, err := librarydb.New(c.store.Read()).CountConvertingFile(ctx, mediaObjectID)
	if err != nil {
		return false, fmt.Errorf("library: conversion of file %d: %w", mediaObjectID, err)
	}
	return count > 0, nil
}

// NeverArrived pages the items of a category the peer may hold something of that is neither here nor recorded as away.
func (c Cold) NeverArrived(ctx context.Context, categoryID, peerID, after, limit int64) ([]int64, error) {
	ids, err := librarydb.New(c.store.Read()).ListColdNeverArrived(ctx, librarydb.ListColdNeverArrivedParams{CategoryID: categoryID, PeerID: peerID, AfterID: after, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("library: items of category %d never arrived: %w", categoryID, err)
	}
	return ids, nil
}

// ColdGone is a part recorded as away that the peer no longer has.
type ColdGone struct {
	ItemID, WorkID int64
	Ref            string
	WasMonitored   bool
}

// Gone lists at most limit parts of a category recorded as away whose work the peer no longer has any file of.
func (c Cold) Gone(ctx context.Context, categoryID, peerID, limit int64) ([]ColdGone, error) {
	rows, err := librarydb.New(c.store.Read()).ListColdGone(ctx, librarydb.ListColdGoneParams{CategoryID: categoryID, PeerID: peerID, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("library: parts of category %d the peer lost: %w", categoryID, err)
	}
	gone := make([]ColdGone, len(rows))
	for index, row := range rows {
		gone[index] = ColdGone{ItemID: row.DesiredItemID, WorkID: row.WorkID, Ref: row.MediaRef, WasMonitored: row.WasMonitored != 0}
	}
	return gone, nil
}

// Refs are the part refs of a work recorded as away.
func (c Cold) Refs(ctx context.Context, workID int64) (map[string]bool, error) {
	rows, err := librarydb.New(c.store.Read()).ListColdRefsOfWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: parts of work %d away: %w", workID, err)
	}
	refs := make(map[string]bool, len(rows))
	for _, ref := range rows {
		refs[ref] = true
	}
	return refs, nil
}

// Elsewhere says whether a work is kept by the paired instance.
func (c Cold) Elsewhere(ctx context.Context, workID int64) (bool, error) {
	count, err := librarydb.New(c.store.Read()).CountElsewhereWork(ctx, workID)
	if err != nil {
		return false, fmt.Errorf("library: work %d elsewhere: %w", workID, err)
	}
	return count > 0, nil
}
