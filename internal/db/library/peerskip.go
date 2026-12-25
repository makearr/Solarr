package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ErrNoSkip reports a title that is not listed as removed here.
var ErrNoSkip = errors.New("library: no title removed here by that id")

// SkipReason says why a sync pass took nothing of a paired instance's title.
type SkipReason string

// The reasons, as the schema knows them.
const (
	SkipDeclined  SkipReason = "declined"
	SkipAmbiguous SkipReason = "ambiguous"
	SkipNoIDs     SkipReason = "no_ids"
	SkipFailed    SkipReason = "failed"
)

// PeerSkip is one title of a paired instance that is not taken over for a library here.
type PeerSkip struct {
	PeerWorkID int64
	Reason     SkipReason
	Title      string
	Year       int
	// Again says a person asked for it, so the next pass takes it.
	Again bool
}

// SetPeerSkip lists a title as passed over, or with no reason takes it off the list.
func (p Peers) SetPeerSkip(ctx context.Context, peerID, categoryID int64, skip PeerSkip, now int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if skip.Reason == "" {
			return queries.DropPeerSkip(ctx, librarydb.DropPeerSkipParams{PeerID: peerID, CategoryID: categoryID, PeerWorkID: skip.PeerWorkID})
		}
		return queries.SetPeerSkip(ctx, librarydb.SetPeerSkipParams{
			PeerID: peerID, CategoryID: categoryID, PeerWorkID: skip.PeerWorkID, Reason: string(skip.Reason), Title: skip.Title, Year: int64(skip.Year), At: now,
		})
	})
	if err != nil {
		return fmt.Errorf("library: skipped title %d of peer %d: %w", skip.PeerWorkID, peerID, err)
	}
	return nil
}

// PeerSkips lists a pair's passed-over titles by title, those after the one given.
func (p Peers) PeerSkips(ctx context.Context, peerID, categoryID int64, afterTitle string, afterID int64, page int) ([]PeerSkip, error) {
	rows, err := librarydb.New(p.store.Read()).ListPeerSkips(ctx, librarydb.ListPeerSkipsParams{
		PeerID: peerID, CategoryID: categoryID, AfterTitle: afterTitle, AfterID: afterID, Page: int64(page),
	})
	if err != nil {
		return nil, fmt.Errorf("library: skipped titles of peer %d: %w", peerID, err)
	}
	skips := make([]PeerSkip, len(rows))
	for at, row := range rows {
		skips[at] = PeerSkip{PeerWorkID: row.PeerWorkID, Reason: SkipReason(row.Reason), Title: row.Title, Year: int(row.Year), Again: row.Again != 0}
	}
	return skips, nil
}

// CountPeerSkips counts a pair's passed-over titles by reason.
func (p Peers) CountPeerSkips(ctx context.Context, peerID, categoryID int64) (map[SkipReason]int64, error) {
	rows, err := librarydb.New(p.store.Read()).CountPeerSkips(ctx, librarydb.CountPeerSkipsParams{PeerID: peerID, CategoryID: categoryID})
	if err != nil {
		return nil, fmt.Errorf("library: count skipped titles of peer %d: %w", peerID, err)
	}
	counts := map[SkipReason]int64{}
	for _, row := range rows {
		counts[SkipReason(row.Reason)] = row.Works
	}
	return counts, nil
}

// AskPeerSkipAgain marks a title removed here to be taken over again.
func (p Peers) AskPeerSkipAgain(ctx context.Context, peerID, categoryID, peerWorkID int64) error {
	var marked int64
	err := p.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) (err error) {
		marked, err = librarydb.New(tx).AskPeerSkipAgain(ctx, librarydb.AskPeerSkipAgainParams{PeerID: peerID, CategoryID: categoryID, PeerWorkID: peerWorkID})
		return err
	})
	if err != nil {
		return fmt.Errorf("library: ask for title %d of peer %d again: %w", peerWorkID, peerID, err)
	}
	if marked == 0 {
		return ErrNoSkip
	}
	return nil
}

// PeerSkipsAskedAgain lists the titles of a pair a person asked for again.
func (p Peers) PeerSkipsAskedAgain(ctx context.Context, peerID, categoryID int64, page int) ([]int64, error) {
	ids, err := librarydb.New(p.store.Read()).ListPeerSkipsAskedAgain(ctx, librarydb.ListPeerSkipsAskedAgainParams{PeerID: peerID, CategoryID: categoryID, Page: int64(page)})
	if err != nil {
		return nil, fmt.Errorf("library: titles of peer %d asked for again: %w", peerID, err)
	}
	return ids, nil
}
