package works

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
)

// What a list's row is about.
const (
	ListedWork   = "work"
	ListedPerson = "person"
)

// ListedLookup reads what the alias lists say a name stands for.
type ListedLookup interface {
	StandingFor(ctx context.Context, mediaType string, categoryID int64, entity, name string) []library.Standing
}

// maxListedSearches bounds the extra searches the lists cost one name.
const maxListedSearches = 3

// Standing is what the alias lists say the names a file or folder carries stand for.
type Standing struct{ claims []listedClaim }

type listedClaim struct {
	said string
	rows []library.Standing
}

// ListsSay asks the lists about every reading of a name; a nil lookup knows nothing.
func ListsSay(ctx context.Context, lists ListedLookup, mediaType string, categoryID int64, entity string, said ...string) Standing {
	var standing Standing
	if lists == nil {
		return standing
	}
	var asked []string
	for _, name := range said {
		key := library.AliasKey(name)
		if key == "" || slices.Contains(asked, key) {
			continue
		}
		asked = append(asked, key)
		if rows := lists.StandingFor(ctx, mediaType, categoryID, entity, name); len(rows) > 0 {
			standing.claims = append(standing.claims, listedClaim{said: name, rows: rows})
		}
	}
	return standing
}

// And adds that said stands for name, as the name itself says: a tail cut off it. The same two are nothing to add.
func (s Standing) And(said, name string) Standing {
	if library.AliasKey(said) != library.AliasKey(name) {
		s.claims = append(slices.Clone(s.claims), listedClaim{said: said, rows: []library.Standing{{Name: name}}})
	}
	return s
}

// Names are what the lists say the names stand for, to be searched as well.
func (s Standing) Names() []string {
	var names, keys []string
	for _, claim := range s.claims {
		for _, row := range claim.rows {
			key := library.AliasKey(row.Name)
			if key == "" || key == library.AliasKey(claim.said) || slices.Contains(keys, key) || len(names) == maxListedSearches {
				continue
			}
			names, keys = append(names, row.Name), append(keys, key)
		}
	}
	return names
}

// Candidate is what a search hit says of itself: its ids by source and the names its source gives it.
type Candidate struct {
	IDs    map[string]string
	Titles []string
	// Foreign says its titles are in a language the library does not want; a source that names no language never is.
	Foreign bool
}

// Mark hands known each candidate a list says goes by one of the names. A name the lists give several things decides
// nothing, and neither does one another candidate is called itself, unless that one is foreign: those the listed ones
// beat are returned, to be left out of the choice.
func (s Standing) Mark(candidates int, candidate func(int) Candidate, known func(int, string)) (beaten []int) {
	for _, claim := range s.claims {
		if severalStand(claim.rows) {
			continue
		}
		said := library.AliasKey(claim.said)
		var named, foreign []int
		own := false
		for i := range candidates {
			one := candidate(i)
			switch {
			case stands(claim.rows, one):
				named = append(named, i)
			case slices.ContainsFunc(one.Titles, func(title string) bool { return library.AliasKey(title) == said }):
				if one.Foreign {
					foreign = append(foreign, i)
				} else {
					own = true
				}
			}
		}
		if own || len(named) == 0 {
			continue
		}
		for _, i := range named {
			known(i, claim.said)
		}
		beaten = append(beaten, foreign...)
	}
	return beaten
}

// severalStand says the rows name more than one thing: rows of two names, or of none and two ids.
func severalStand(rows []library.Standing) bool {
	var things []string
	for _, row := range rows {
		thing := library.AliasKey(row.Name)
		if thing == "" {
			thing = row.Provider + ":" + row.ExternalID
		}
		if !slices.Contains(things, thing) {
			things = append(things, thing)
		}
	}
	return len(things) > 1
}

// stands says a row means this candidate: by its id, else by its name where the candidate holds no other id of the
// row's source, which would make it a namesake.
func stands(rows []library.Standing, candidate Candidate) bool {
	return slices.ContainsFunc(rows, func(row library.Standing) bool {
		if id := candidate.IDs[row.Provider]; row.Provider != "" && id != "" {
			return id == row.ExternalID
		}
		key := library.AliasKey(row.Name)
		return key != "" && slices.ContainsFunc(candidate.Titles, func(title string) bool { return library.AliasKey(title) == key })
	})
}
