package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// The kinds of a preferred name.
const (
	nameAlbum  = "album"
	nameArtist = "artist"
	nameTrack  = "track"
)

// PreferredNames are what a name style leads with for one album; an empty one keeps the album's own.
type PreferredNames struct {
	Album, Artist string
	// Tracks are by recording id.
	Tracks map[string]string
}

// NamesToAsk is an album not asked for a style yet, with its ids at the source; ArtistID is empty without one.
type NamesToAsk struct {
	WorkID                        int64
	Title, ReleaseGroup, ArtistID string
}

// NamesAskedOf says which ids of a work NamesStore.ToAsk reads.
type NamesAskedOf struct {
	GroupProvider, ArtistProvider, ArtistRole string
}

// NamesStore keeps the names each style prefers over an album's own.
type NamesStore struct{ store *store.Store }

// NewNamesStore builds it over an open library store.
func NewNamesStore(opened *store.Store) NamesStore { return NamesStore{store: opened} }

// ToAsk answers the albums with files under the roots never asked for style, after afterID, by id.
func (n NamesStore) ToAsk(ctx context.Context, of NamesAskedOf, style string, rootFolderIDs []int64, afterID int64, limit int) ([]NamesToAsk, error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(n.store.Read()).ListWorksToAskNames(ctx, librarydb.ListWorksToAskNamesParams{
		GroupProvider: of.GroupProvider, ArtistRole: of.ArtistRole, ArtistProvider: of.ArtistProvider,
		AfterID: afterID, RootFolderIds: string(roots), Style: style, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list albums to ask names: %w", err)
	}
	works := make([]NamesToAsk, len(rows))
	for i, row := range rows {
		works[i] = NamesToAsk{WorkID: row.WorkID, Title: row.CanonicalTitle, ReleaseGroup: row.ReleaseGroup, ArtistID: row.ArtistID}
	}
	return works, nil
}

// Answer makes names the album's whole set for style and notes it asked.
func (n NamesStore) Answer(ctx context.Context, workID int64, style string, names PreferredNames, askedAt int64) error {
	err := n.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeletePreferredNames(ctx, librarydb.DeletePreferredNamesParams{WorkID: workID, Style: style}); err != nil {
			return err
		}
		put := func(kind, recording, name string) error {
			if name == "" {
				return nil
			}
			return queries.CreatePreferredName(ctx, librarydb.CreatePreferredNameParams{WorkID: workID, Style: style, Kind: kind, Recording: recording, Name: name})
		}
		if err := put(nameAlbum, "", names.Album); err != nil {
			return err
		}
		if err := put(nameArtist, "", names.Artist); err != nil {
			return err
		}
		for recording, name := range names.Tracks {
			if err := put(nameTrack, recording, name); err != nil {
				return err
			}
		}
		return queries.SetPreferredNamesAsked(ctx, librarydb.SetPreferredNamesAskedParams{WorkID: workID, Style: style, AskedAt: askedAt})
	})
	if err != nil {
		return fmt.Errorf("library: record preferred names of work %d: %w", workID, err)
	}
	return nil
}

// Of answers the names style prefers for a work.
func (n NamesStore) Of(ctx context.Context, workID int64, style string) (PreferredNames, error) {
	rows, err := librarydb.New(n.store.Read()).ListPreferredNames(ctx, librarydb.ListPreferredNamesParams{WorkID: workID, Style: style})
	if err != nil {
		return PreferredNames{}, fmt.Errorf("library: preferred names of work %d: %w", workID, err)
	}
	var names PreferredNames
	for _, row := range rows {
		switch row.Kind {
		case nameAlbum:
			names.Album = row.Name
		case nameArtist:
			names.Artist = row.Name
		case nameTrack:
			if names.Tracks == nil {
				names.Tracks = map[string]string{}
			}
			names.Tracks[row.Recording] = row.Name
		}
	}
	return names, nil
}
