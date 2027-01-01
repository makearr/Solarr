package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// MergeSpellings merges the people one provider keys by name whose names are two spellings of one writer: keys are the
// just written ones, key says what two spellings share and is empty for a name never to merge. Two whose ids at another
// provider differ, or whose births do, stay two. It answers how many were merged.
func (p People) MergeSpellings(ctx context.Context, provider string, keys []string, key func(name string) string) (int, error) {
	merged := 0
	queries := librarydb.New(p.store.Read())
	for _, external := range keys {
		// The longest word is the likeliest surname, and every spelling of a person holds it.
		word := ""
		for _, part := range strings.Fields(external) {
			if len([]rune(part)) > len([]rune(word)) {
				word = part
			}
		}
		if len([]rune(word)) < 2 {
			continue
		}
		written, err := queries.GetPersonByExternalID(ctx, librarydb.GetPersonByExternalIDParams{Provider: provider, ExternalID: external})
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return merged, fmt.Errorf("library: person %s:%s: %w", provider, external, err)
		}
		same := key(written.Name)
		if same == "" {
			continue
		}
		found, err := queries.ListPeopleByKeyWord(ctx, librarydb.ListPeopleByKeyWordParams{Provider: provider, Pattern: "%" + word + "%"})
		if err != nil {
			return merged, fmt.Errorf("library: people like %q: %w", word, err)
		}
		found = slices.DeleteFunc(found, func(row librarydb.ListPeopleByKeyWordRow) bool { return key(row.Name) != same })
		if len(found) < 2 {
			continue
		}
		// Kept: the one a person named, then the music artist (folders are named by it), the followed, the more credited.
		ids := map[int64][]librarydb.PersonExternalID{}
		for _, row := range found {
			if ids[row.ID], err = queries.ListPersonExternalIDs(ctx, row.ID); err != nil {
				return merged, fmt.Errorf("library: ids of person %d: %w", row.ID, err)
			}
		}
		artist := func(id int64) int64 {
			if slices.ContainsFunc(ids[id], func(e librarydb.PersonExternalID) bool { return e.Provider == musicbrainzArtistProvider }) {
				return 1
			}
			return 0
		}
		slices.SortStableFunc(found, func(a, b librarydb.ListPeopleByKeyWordRow) int {
			for _, by := range [][2]int64{{a.NameLocked, b.NameLocked}, {artist(a.ID), artist(b.ID)}, {a.Monitored, b.Monitored}, {a.Credits, b.Credits}} {
				if by[0] != by[1] {
					return int(max(-1, min(1, by[1]-by[0])))
				}
			}
			return 0
		})
		winner := found[0]
		kept := slices.Clone(ids[winner.ID])
		born := winner.Born.String
		for _, other := range found[1:] {
			// Two names a person gave are two people they know.
			if other.NameLocked == 1 && winner.NameLocked == 1 || !bornCompatible(born, other.Born.String) || !oneHuman(provider, kept, ids[other.ID]) {
				continue
			}
			err := p.mergePeople(ctx, other.ID, winner.ID, PersonMergeSameName)
			if errors.Is(err, errMergeRefused) {
				continue
			}
			if err != nil {
				return merged, err
			}
			merged, kept = merged+1, append(kept, ids[other.ID]...)
			if born == "" {
				born = other.Born.String
			}
		}
	}
	return merged, nil
}

// oneHuman is false when two people hold different ids of one provider, or either is an adult library's performer.
func oneHuman(keyedBy string, a, b []librarydb.PersonExternalID) bool {
	adult := func(e librarydb.PersonExternalID) bool { return isAdultProvider(e.Provider) }
	if slices.ContainsFunc(a, adult) || slices.ContainsFunc(b, adult) {
		return false
	}
	return !slices.ContainsFunc(a, func(mine librarydb.PersonExternalID) bool {
		return mine.Provider != keyedBy && mine.Provider != providerWikidataNone && slices.ContainsFunc(b, func(theirs librarydb.PersonExternalID) bool {
			return theirs.Provider == mine.Provider && theirs.ExternalID != mine.ExternalID
		})
	})
}
