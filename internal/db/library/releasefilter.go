package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ReleaseFilters are a work's own rules for the releases offered for it (work_release_filter).
type ReleaseFilters struct{ store *store.Store }

// NewReleaseFilters builds it over an open library store.
func NewReleaseFilters(opened *store.Store) ReleaseFilters { return ReleaseFilters{store: opened} }

// ReleaseFilter is one stored rule; Prefix narrows it to part of the work ('s03'), "" to all of it.
type ReleaseFilter struct {
	Prefix  string
	Kind    string
	Value   string
	IsRegex bool
	Score   int64
}

// List answers a work's rules in the order they were made.
func (r ReleaseFilters) List(ctx context.Context, workID int64) ([]ReleaseFilter, error) {
	rows, err := librarydb.New(r.store.Read()).ListWorkReleaseFilters(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list release filters: %w", err)
	}
	filters := make([]ReleaseFilter, len(rows))
	for i, row := range rows {
		filters[i] = ReleaseFilter{Prefix: row.MediaRefPrefix, Kind: row.Kind, Value: row.Value, IsRegex: row.IsRegex == 1, Score: row.Score}
	}
	return filters, nil
}

// Replace makes the given rules the work's whole set.
func (r ReleaseFilters) Replace(ctx context.Context, workID int64, filters []ReleaseFilter) error {
	err := r.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteWorkReleaseFilters(ctx, workID); err != nil {
			return err
		}
		for _, filter := range filters {
			regex := int64(0)
			if filter.IsRegex {
				regex = 1
			}
			if err := queries.CreateWorkReleaseFilter(ctx, librarydb.CreateWorkReleaseFilterParams{
				WorkID: workID, MediaRefPrefix: filter.Prefix, Kind: filter.Kind, Value: filter.Value, IsRegex: regex,
				Score: filter.Score, CreatedAt: r.store.Now().Unix(),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: replace release filters: %w", err)
	}
	return nil
}

// ForWork answers the rules a work's releases are held against: its own, or without any, those of who it comes from
// and of its tags.
func (r ReleaseFilters) ForWork(ctx context.Context, workID int64) ([]ReleaseFilter, error) {
	own, err := r.List(ctx, workID)
	if err != nil || len(own) > 0 {
		return own, err
	}
	tags, err := TagsInEffect(ctx, r.store, workID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(tags))
	for i, tag := range tags {
		ids[i] = tag.ID
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("library: encode tag ids: %w", err)
	}
	rows, err := librarydb.New(r.store.Read()).ListInheritedReleaseFilters(ctx, librarydb.ListInheritedReleaseFiltersParams{
		WorkID: workID, TagIds: string(encoded),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list inherited release filters: %w", err)
	}
	return followFilters(rows), nil
}

// ListOfSubject answers the rules kept on a followed person, organisation or tag.
func (r ReleaseFilters) ListOfSubject(ctx context.Context, subject Subject) ([]ReleaseFilter, error) {
	person, organisation, tag := subject.columns()
	rows, err := librarydb.New(r.store.Read()).ListSubjectReleaseFilters(ctx, librarydb.ListSubjectReleaseFiltersParams{
		PersonID: person, OrganisationID: organisation, TagID: tag,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list followed release filters: %w", err)
	}
	return followFilters(rows), nil
}

// ReplaceOfSubject makes the given rules the whole set of a followed person, organisation or tag.
func (r ReleaseFilters) ReplaceOfSubject(ctx context.Context, subject Subject, filters []ReleaseFilter) error {
	person, organisation, tag := subject.columns()
	err := r.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteSubjectReleaseFilters(ctx, librarydb.DeleteSubjectReleaseFiltersParams{
			PersonID: person, OrganisationID: organisation, TagID: tag,
		}); err != nil {
			return err
		}
		for _, filter := range filters {
			regex := int64(0)
			if filter.IsRegex {
				regex = 1
			}
			if err := queries.CreateSubjectReleaseFilter(ctx, librarydb.CreateSubjectReleaseFilterParams{
				PersonID: person, OrganisationID: organisation, TagID: tag, Kind: filter.Kind, Value: filter.Value, IsRegex: regex,
				Score: filter.Score, CreatedAt: r.store.Now().Unix(),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: replace followed release filters: %w", err)
	}
	return nil
}

// SubjectExists says whether the person, organisation or tag is known.
func (r ReleaseFilters) SubjectExists(ctx context.Context, subject Subject) (bool, error) {
	queries := librarydb.New(r.store.Read())
	var err error
	switch subject.Type {
	case SubjectTag:
		_, err = queries.GetTag(ctx, subject.ID)
	case "organisation":
		_, err = queries.GetOrganisation(ctx, subject.ID)
	default:
		_, err = queries.GetPerson(ctx, subject.ID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("library: read %s %d: %w", subject.Type, subject.ID, err)
	}
	return true, nil
}

// SubjectTag is the tag as a subject of release filters; nothing follows a tag.
const SubjectTag = "tag"

// columns is the subject as the id column it is stored in, the others null.
func (s Subject) columns() (person, organisation, tag sql.NullInt64) {
	id := sql.NullInt64{Int64: s.ID, Valid: true}
	switch s.Type {
	case SubjectTag:
		return person, organisation, id
	case "organisation":
		return person, id, tag
	}
	return id, organisation, tag
}

func followFilters(rows []librarydb.SubjectReleaseFilter) []ReleaseFilter {
	filters := make([]ReleaseFilter, len(rows))
	for i, row := range rows {
		filters[i] = ReleaseFilter{Kind: row.Kind, Value: row.Value, IsRegex: row.IsRegex == 1, Score: row.Score}
	}
	return filters
}
