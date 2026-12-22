package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// userTagSource marks tag assignments a person made, which a provider refresh never clears (ADR-33).
const userTagSource = "user"

// ProfileOverride answers the quality profile an item was given of its own; found is false for the library's.
func (d Desired) ProfileOverride(ctx context.Context, itemID int64) (profileID int64, found bool, err error) {
	profileID, err = librarydb.New(d.store.Read()).GetDesiredProfileOverride(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("library: profile override of item %d: %w", itemID, err)
	}
	return profileID, true, nil
}

// SetProfileOverride gives an item its own quality profile; nil returns it to the library's.
func (d Desired) SetProfileOverride(ctx context.Context, itemID int64, profileID *int64) error {
	err := d.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if profileID == nil {
			return queries.ClearDesiredProfileOverride(ctx, itemID)
		}
		if err := queries.SetDesiredProfileOverride(ctx, librarydb.SetDesiredProfileOverrideParams{
			DesiredItemID: itemID, ProfileID: *profileID,
		}); err != nil {
			return err
		}
		return queries.MarkDesiredItemDirty(ctx, itemID)
	})
	if err != nil {
		return fmt.Errorf("library: set profile override of item %d: %w", itemID, err)
	}
	return nil
}

// Overrides answers both of an item's own choices in one read; an id of 0 is the library's.
func (d Desired) Overrides(ctx context.Context, itemID int64) (profileID, targetID int64, err error) {
	row, err := librarydb.New(d.store.Read()).GetDesiredOverrides(ctx, itemID)
	if err != nil {
		return 0, 0, fmt.Errorf("library: overrides of item %d: %w", itemID, err)
	}
	return row.ProfileID, row.TargetID, nil
}

// SetProfileOverrideForWork gives every item of a work the profile an add chose for it on purpose.
func (d Desired) SetProfileOverrideForWork(ctx context.Context, workID, profileID int64) error {
	err := d.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetDesiredProfileOverrideForWork(ctx, librarydb.SetDesiredProfileOverrideForWorkParams{
			ProfileID: profileID, WorkID: workID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: set profile override of work %d: %w", workID, err)
	}
	return nil
}

// TargetOverride answers the quality target an item was given of its own; found is false for the library's.
func (d Desired) TargetOverride(ctx context.Context, itemID int64) (targetID int64, found bool, err error) {
	targetID, err = librarydb.New(d.store.Read()).GetDesiredTargetOverride(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("library: target override of item %d: %w", itemID, err)
	}
	return targetID, true, nil
}

// SetTargetOverride gives an item its own quality target; nil returns it to the library's.
func (d Desired) SetTargetOverride(ctx context.Context, itemID int64, targetID *int64) error {
	err := d.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if targetID == nil {
			if err := queries.ClearDesiredTargetOverride(ctx, itemID); err != nil {
				return err
			}
		} else if err := queries.SetDesiredTargetOverride(ctx, librarydb.SetDesiredTargetOverrideParams{DesiredItemID: itemID, TargetID: *targetID}); err != nil {
			return err
		}
		return queries.MarkDesiredItemDirty(ctx, itemID)
	})
	if err != nil {
		return fmt.Errorf("library: set target override of item %d: %w", itemID, err)
	}
	return nil
}

// TagName is one tag as the edit dialog offers it.
type TagName struct {
	ID   int64
	Name string
}

// UserTags answers the tags a person assigned to a work.
func (p People) UserTags(ctx context.Context, workID int64) ([]TagName, error) {
	return p.SubjectUserTags(ctx, Subject{Type: subjectWork, ID: workID})
}

// SubjectUserTags answers the tags a person assigned to a work, person or organisation.
func (p People) SubjectUserTags(ctx context.Context, subject Subject) ([]TagName, error) {
	rows, err := librarydb.New(p.store.Read()).ListTagNamesForSubjectBySource(ctx,
		librarydb.ListTagNamesForSubjectBySourceParams{SubjectType: subject.Type, SubjectID: subject.ID, Source: userTagSource})
	if err != nil {
		return nil, fmt.Errorf("library: user tags of %s %d: %w", subject.Type, subject.ID, err)
	}
	tags := make([]TagName, len(rows))
	for i, row := range rows {
		tags[i] = TagName{ID: row.TagID, Name: row.TagName}
	}
	return tags, nil
}

// SetUserTags makes names the work's own tags: a name its genre tree knows is that tag, any other a free label, created
// when new; provider-assigned tags are untouched.
func (p People) SetUserTags(ctx context.Context, workID int64, genreTree string, names []string) error {
	return p.SetSubjectUserTags(ctx, Subject{Type: subjectWork, ID: workID}, genreTree, names)
}

// SetSubjectUserTags is SetUserTags for a work, person or organisation.
func (p People) SetSubjectUserTags(ctx context.Context, subject Subject, genreTree string, names []string) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.ClearProviderTagAssignments(ctx, librarydb.ClearProviderTagAssignmentsParams{
			SubjectType: subject.Type, SubjectID: subject.ID, Source: userTagSource,
		}); err != nil {
			return fmt.Errorf("clear existing: %w", err)
		}
		for _, name := range names {
			ids, err := userTag(ctx, queries, genreTree, name)
			if err != nil {
				return fmt.Errorf("tag %q: %w", name, err)
			}
			for _, id := range ids {
				if err := queries.AssignTag(ctx, librarydb.AssignTagParams{
					TagID: id, SubjectType: subject.Type, SubjectID: subject.ID, Source: userTagSource,
				}); err != nil {
					return fmt.Errorf("assign tag %q: %w", name, err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: set user tags of %s %d: %w", subject.Type, subject.ID, err)
	}
	return nil
}

// subjectWork is a work as the subject of a tag assignment.
const subjectWork = "work"

// userTag is the tag a person's name means: the genre tree's by name or alias, else the free label, created when new.
func userTag(ctx context.Context, queries *librarydb.Queries, genreTree, name string) ([]int64, error) {
	if genreTree != "" {
		if tag, err := queries.GetTagBySlug(ctx, genreTreeSlug(genreTree, name)); err == nil {
			return []int64{tag.ID}, nil
		}
		ids, err := queries.ListTagsByAlias(ctx, librarydb.ListTagsByAliasParams{Alias: slugify(name), GenreTree: genreTree})
		if err != nil || len(ids) > 0 {
			return ids, err
		}
	}
	if tag, err := queries.GetTagBySlug(ctx, genreTreeSlug("", name)); err == nil {
		return []int64{tag.ID}, nil
	}
	if slugify(name) == "" {
		return nil, ErrTagName
	}
	id, err := createTag(ctx, queries, name, "", userTagSource, 0)
	if errors.Is(err, ErrTagBlocked) {
		return nil, nil
	}
	return []int64{id}, err
}

// ErrTagExists reports a rename onto a name another tag already has.
var ErrTagExists = errors.New("library: a tag with that name exists")

// PinOffDefaultProfiles gives every item of a library that was added under another profile than the library's
// default an override of that profile, in chunks of 200, and says how many it pinned.
func (d Desired) PinOffDefaultProfiles(ctx context.Context, categoryID, defaultProfileID int64) (int64, error) {
	var total int64
	for {
		var pinned int64
		err := d.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			var err error
			pinned, err = librarydb.New(tx).PinOffDefaultProfiles(ctx, librarydb.PinOffDefaultProfilesParams{
				CategoryID: categoryID, DefaultProfileID: defaultProfileID, PageSize: 200,
			})
			return err
		})
		if err != nil {
			return total, fmt.Errorf("library: pin items off the default profile in library %d: %w", categoryID, err)
		}
		total += pinned
		if pinned < 200 {
			return total, nil
		}
	}
}
