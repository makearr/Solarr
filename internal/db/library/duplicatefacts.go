package library

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/samework"
)

// DuplicateWork is a work as the duplicate pass sees it: the facts it is judged by and what says which of two is kept.
type DuplicateWork struct {
	samework.Facts
	MediaType string
	Files     int64
	Monitored bool
	// Richness counts the recorded fields, credits and organisations.
	Richness int64
}

// DuplicateWorks reads the works of ids, in id order; one that is gone is left out.
func (i Identity) DuplicateWorks(ctx context.Context, ids []int64) ([]DuplicateWork, error) {
	return duplicateWorks(ctx, librarydb.New(i.store.Read()), ids)
}

func duplicateWorks(ctx context.Context, queries *librarydb.Queries, ids []int64) ([]DuplicateWork, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("library: work ids: %w", err)
	}
	rows, err := queries.ListWorkDuplicateFacts(ctx, string(list))
	if err != nil {
		return nil, fmt.Errorf("library: duplicate facts: %w", err)
	}
	works := make([]DuplicateWork, len(rows))
	at := make(map[int64]int, len(rows))
	for index, row := range rows {
		works[index] = DuplicateWork{
			Facts: samework.Facts{
				ID: row.ID, Title: row.Title, Year: int(row.Year), Date: row.Released, RuntimeMs: row.RuntimeMs, Maker: row.Maker,
				MakerName: row.MakerName, Kind: row.Subtype, Disambiguation: row.Disambiguation, Tracks: int(row.Parts),
			},
			MediaType: row.MediaType, Files: row.Files, Monitored: row.Monitored == 1, Richness: row.Fields,
		}
		if row.MakerName != "" {
			works[index].MakerNames = []string{row.MakerName}
		}
		at[row.ID] = index
	}
	credits, err := queries.ListWorkDuplicateCredits(ctx, string(list))
	if err != nil {
		return nil, fmt.Errorf("library: duplicate credits: %w", err)
	}
	for _, row := range credits {
		work := &works[at[row.WorkID]]
		work.Richness++
		if row.Role == "director" {
			work.MakerNames = append(work.MakerNames, row.Name)
		}
		if n := len(work.Cast); n == 0 || work.Cast[n-1] != row.PersonID {
			work.Cast = append(work.Cast, row.PersonID)
			work.CastNames = append(work.CastNames, row.Name)
			work.CastKeys = append(work.CastKeys, []string{samework.PersonKey(row.Name)})
		}
	}
	aliases, err := queries.ListWorkDuplicateCastAliases(ctx, string(list))
	if err != nil {
		return nil, fmt.Errorf("library: duplicate cast names: %w", err)
	}
	for _, row := range aliases {
		work := &works[at[row.WorkID]]
		// A one-word alias is shared by too many people to say two are one.
		if index, found := slices.BinarySearch(work.Cast, row.PersonID); found && len(strings.Fields(row.Alias)) > 1 {
			work.CastKeys[index] = append(work.CastKeys[index], samework.PersonKey(row.Alias))
		}
	}
	organisations, err := queries.ListWorkDuplicateOrganisations(ctx, string(list))
	if err != nil {
		return nil, fmt.Errorf("library: duplicate studios: %w", err)
	}
	for _, row := range organisations {
		work := &works[at[row.WorkID]]
		work.Richness++
		work.MakerNames = append(work.MakerNames, row.Name)
		work.Orgs = append(work.Orgs, row.OrganisationID)
	}
	forms, err := queries.ListWorkDuplicateForms(ctx, string(list))
	if err != nil {
		return nil, fmt.Errorf("library: duplicate forms: %w", err)
	}
	for _, row := range forms {
		work := &works[at[row.WorkID]]
		work.Kind = strings.TrimPrefix(work.Kind+"+"+row.Value, "+")
	}
	return works, nil
}
