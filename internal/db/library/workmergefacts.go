package library

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/samework"
)

// mergeFacts leaves the kept work with what either record knew (documentation/reference/duplicate-works.md).
func mergeFacts(ctx context.Context, queries *librarydb.Queries, dropID, keepID int64) error {
	// The description's source is read before the fields are united.
	if err := mergeColumns(ctx, queries, dropID, keepID); err != nil {
		return err
	}
	if err := queries.MergeWorkClassifications(ctx, librarydb.MergeWorkClassificationsParams{KeepID: keepID, DropID: dropID, StateKind: MetadataStateKind}); err != nil {
		return fmt.Errorf("classifications: %w", err)
	}
	if err := queries.MergeWorkOrganisations(ctx, librarydb.MergeWorkOrganisationsParams{KeepID: keepID, DropID: dropID}); err != nil {
		return fmt.Errorf("organisations: %w", err)
	}
	if err := queries.MergeWorkFields(ctx, librarydb.MergeWorkFieldsParams{KeepID: keepID, DropID: dropID}); err != nil {
		return fmt.Errorf("fields: %w", err)
	}
	return mergeCredits(ctx, queries, dropID, keepID)
}

// workSource is the best-ranked source of a work's fields, and its place in the order.
func workSource(ctx context.Context, queries *librarydb.Queries, workID int64) (string, int64, error) {
	rows, err := queries.ListWorkSourcePlaces(ctx, workID)
	if err != nil || len(rows) == 0 {
		return "", unplaced, err
	}
	return rows[0].Provider, rows[0].Place, nil
}

// unplaced is the place of a source no order ranks, as the work_field table defaults it.
const unplaced = 999999

func manualFields(ctx context.Context, queries *librarydb.Queries, workID int64) (map[string]string, error) {
	rows, err := queries.ListWorkManualFields(ctx, workID)
	if err != nil {
		return nil, err
	}
	fields := make(map[string]string, len(rows))
	for _, row := range rows {
		fields[row.Field] = row.Value
	}
	return fields, nil
}

// mergeColumns fills the kept work's empty columns and chooses the description; a hand-set value always wins.
func mergeColumns(ctx context.Context, queries *librarydb.Queries, dropID, keepID int64) error {
	drop, err := queries.GetWork(ctx, dropID)
	if err != nil {
		return err
	}
	keep, err := queries.GetWork(ctx, keepID)
	if err != nil {
		return err
	}
	dropManual, err := manualFields(ctx, queries, dropID)
	if err != nil {
		return fmt.Errorf("manual fields: %w", err)
	}
	keepManual, err := manualFields(ctx, queries, keepID)
	if err != nil {
		return fmt.Errorf("manual fields: %w", err)
	}
	description, err := mergedDescription(ctx, queries, drop.Description, keep.Description, dropID, keepID,
		dropManual["description"] != "", keepManual["description"] != "")
	if err != nil {
		return err
	}
	// handSet says only the dropped work's column was set by hand, so it replaces the kept one.
	handSet := func(field string) bool {
		_, dropped := dropManual[field]
		_, kept := keepManual[field]
		return dropped && !kept
	}
	year := keep.Year
	if !year.Valid || handSet("year") {
		year = drop.Year
	}
	facts := librarydb.SetWorkMergedFactsParams{
		ID: keepID, Year: year, Description: description,
		RuntimeMs: keep.RuntimeMs, OriginalLanguage: keep.OriginalLanguage, LeadPersonID: keep.LeadPersonID,
	}
	if !facts.RuntimeMs.Valid {
		facts.RuntimeMs = drop.RuntimeMs
	}
	if !facts.OriginalLanguage.Valid {
		facts.OriginalLanguage = drop.OriginalLanguage
	}
	if !facts.LeadPersonID.Valid {
		facts.LeadPersonID = drop.LeadPersonID
	}
	if err := queries.SetWorkMergedFacts(ctx, facts); err != nil {
		return fmt.Errorf("columns: %w", err)
	}
	if handSet("title") {
		return queries.SetWorkTitle(ctx, librarydb.SetWorkTitleParams{
			CanonicalTitle: drop.CanonicalTitle, SortTitle: drop.SortTitle, UpdatedAt: drop.UpdatedAt, ID: keepID,
		})
	}
	return nil
}

// mergedDescription is the longer description within one source, otherwise the higher-ranked source's.
func mergedDescription(ctx context.Context, queries *librarydb.Queries, drop, keep sql.NullString, dropID, keepID int64, dropManual, keepManual bool) (sql.NullString, error) {
	switch {
	case drop.String == "" || keepManual:
		return keep, nil
	case keep.String == "" || dropManual:
		return drop, nil
	}
	dropSource, dropPlace, err := workSource(ctx, queries, dropID)
	if err != nil {
		return keep, fmt.Errorf("source: %w", err)
	}
	keepSource, keepPlace, err := workSource(ctx, queries, keepID)
	if err != nil {
		return keep, fmt.Errorf("source: %w", err)
	}
	longer := utf8.RuneCountInString(drop.String) > utf8.RuneCountInString(keep.String)
	if dropSource != keepSource && dropPlace != keepPlace {
		longer = dropPlace < keepPlace
	}
	if longer {
		return drop, nil
	}
	return keep, nil
}

// creditedAs answers the person of credits who is name under another record, else 0.
func creditedAs(credits []librarydb.ListWorkCreditsNamedRow, name string) int64 {
	at := slices.IndexFunc(credits, func(held librarydb.ListWorkCreditsNamedRow) bool { return samework.SamePerson(held.Name, name) })
	if at < 0 {
		return 0
	}
	return credits[at].PersonID
}

// mergeCredits unites the two casts: a person under two spellings is credited once, every role of theirs kept.
func mergeCredits(ctx context.Context, queries *librarydb.Queries, dropID, keepID int64) error {
	dropped, err := queries.ListWorkCreditsNamed(ctx, dropID)
	if err != nil {
		return fmt.Errorf("credits: %w", err)
	}
	kept, err := queries.ListWorkCreditsNamed(ctx, keepID)
	if err != nil {
		return fmt.Errorf("credits: %w", err)
	}
	for _, credit := range dropped {
		person := credit.PersonID
		if !slices.ContainsFunc(kept, func(held librarydb.ListWorkCreditsNamedRow) bool { return held.PersonID == person }) {
			if other := creditedAs(kept, credit.Name); other != 0 {
				person = other
			}
		}
		// A character one record leaves out does not make a second credit of the role.
		if credit.Character == "" && slices.ContainsFunc(kept, func(held librarydb.ListWorkCreditsNamedRow) bool {
			return held.PersonID == person && held.Role == credit.Role
		}) {
			continue
		}
		if err := queries.AddWorkCreditIfAbsent(ctx, librarydb.AddWorkCreditIfAbsentParams{
			PersonID: person, WorkID: keepID, Role: credit.Role, Character: credit.Character, Ord: credit.Ord,
		}); err != nil {
			return fmt.Errorf("credit: %w", err)
		}
	}
	return nil
}
