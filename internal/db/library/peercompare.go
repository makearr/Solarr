package library

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PeerSide picks titles by where their files are.
type PeerSide string

// The sides: all is every title with a file on either.
const (
	PeerSideAll   PeerSide = "all"
	PeerSideHere  PeerSide = "here"
	PeerSideThere PeerSide = "there"
	PeerSideBoth  PeerSide = "both"
)

// Compared is a title of a library linked with a paired instance, and who has files of it.
type Compared struct {
	WorkID           int64
	Title, SortTitle string
	Year             int
	Here, There      bool
}

// PeerCompare pages a library's titles with files here or at the peer, by title.
func (p Peers) PeerCompare(ctx context.Context, peerID, categoryID int64, side PeerSide, afterTitle string, afterID, limit int64) ([]Compared, error) {
	here, there := int64(-1), int64(-1)
	switch side {
	case PeerSideHere:
		here, there = 1, 0
	case PeerSideThere:
		here, there = 0, 1
	case PeerSideBoth:
		here, there = 1, 1
	}
	rows, err := librarydb.New(p.store.Read()).ListPeerCompare(ctx, librarydb.ListPeerCompareParams{
		CategoryID: categoryID, PeerID: peerID, AfterTitle: afterTitle, AfterID: afterID, WantHere: here, WantThere: there, Page: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("library: compare with paired instance %d: %w", peerID, err)
	}
	titles := make([]Compared, len(rows))
	for at, row := range rows {
		titles[at] = Compared{WorkID: row.ID, Title: row.CanonicalTitle, SortTitle: row.SortTitle, Year: int(row.Year.Int64), Here: row.Here != 0, There: row.There != 0}
	}
	return titles, nil
}
