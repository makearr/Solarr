package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ArrLink is one *Arr item and what it is here.
type ArrLink struct {
	SourceKind, SourceID string
	// LocalKind is "work", "person" or "organisation".
	LocalKind string
	LocalID   int64
	// SyncedMonitored is the monitored flag last pushed to or pulled from the *Arr; nil before either happened.
	SyncedMonitored *bool
	// FollowedAt is when the people sync made the follow this link stands for; 0 when it made none.
	FollowedAt int64
}

// ArrLinks keeps which work, person or organisation each item of a connected *Arr is, for sending monitoring back.
type ArrLinks struct{ store *store.Store }

// NewArrLinks builds it over an open library store.
func NewArrLinks(opened *store.Store) ArrLinks { return ArrLinks{store: opened} }

// Link records what an *Arr item is here; a later import's answer replaces an earlier one.
func (l ArrLinks) Link(ctx context.Context, instanceID int64, link ArrLink) error {
	err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertArrLink(ctx, librarydb.UpsertArrLinkParams{
			InstanceID: instanceID, SourceKind: link.SourceKind, SourceID: link.SourceID, LocalKind: link.LocalKind, LocalID: link.LocalID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: link %s %s of instance %d: %w", link.SourceKind, link.SourceID, instanceID, err)
	}
	return nil
}

// SetSynced remembers the monitored flag both sides now agree on, so the next run can tell which side changed.
func (l ArrLinks) SetSynced(ctx context.Context, instanceID int64, link ArrLink, monitored bool) error {
	err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetArrLinkSynced(ctx, librarydb.SetArrLinkSyncedParams{
			SyncedMonitored: sql.NullInt64{Int64: boolToInt(monitored), Valid: true},
			InstanceID:      instanceID, SourceKind: link.SourceKind, SourceID: link.SourceID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: record sync of %s %s of instance %d: %w", link.SourceKind, link.SourceID, instanceID, err)
	}
	return nil
}

// ForInstance lists every item of one connection that an import matched.
func (l ArrLinks) ForInstance(ctx context.Context, instanceID int64) ([]ArrLink, error) {
	rows, err := librarydb.New(l.store.Read()).ListArrLinksForInstance(ctx, instanceID)
	if err != nil {
		return nil, fmt.Errorf("library: links of instance %d: %w", instanceID, err)
	}
	links := make([]ArrLink, 0, len(rows))
	for _, row := range rows {
		link := ArrLink{SourceKind: row.SourceKind, SourceID: row.SourceID, LocalKind: row.LocalKind, LocalID: row.LocalID, FollowedAt: row.FollowedAt}
		if row.SyncedMonitored.Valid {
			synced := row.SyncedMonitored.Int64 == 1
			link.SyncedMonitored = &synced
		}
		links = append(links, link)
	}
	return links, nil
}

// Forget removes every link of a deleted connection.
func (l ArrLinks) Forget(ctx context.Context, instanceID int64) error {
	err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteArrLinksForInstance(ctx, instanceID)
	})
	if err != nil {
		return fmt.Errorf("library: forget links of instance %d: %w", instanceID, err)
	}
	return nil
}

// SetWatched records what both sides agree on for a person or studio, and the follow the sync made for it.
func (l ArrLinks) SetWatched(ctx context.Context, instanceID int64, link ArrLink, monitored bool, followedAt int64) error {
	err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetArrLinkWatched(ctx, librarydb.SetArrLinkWatchedParams{
			SyncedMonitored: sql.NullInt64{Int64: boolToInt(monitored), Valid: true}, FollowedAt: followedAt,
			InstanceID: instanceID, SourceKind: link.SourceKind, SourceID: link.SourceID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: record watch of %s %s of instance %d: %w", link.SourceKind, link.SourceID, instanceID, err)
	}
	return nil
}

// ForgetSubjects removes a connection's links to people and studios; its links to works stay.
func (l ArrLinks) ForgetSubjects(ctx context.Context, instanceID int64) error {
	err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteArrSubjectLinksForInstance(ctx, instanceID)
	})
	if err != nil {
		return fmt.Errorf("library: forget people links of instance %d: %w", instanceID, err)
	}
	return nil
}

// NewestOwnFollow is when the newest enabled follow that no people sync made was made; 0 when there is none.
func (l ArrLinks) NewestOwnFollow(ctx context.Context, subject Subject) (int64, error) {
	newest, err := librarydb.New(l.store.Read()).NewestOwnFollow(ctx, librarydb.NewestOwnFollowParams{SubjectType: subject.Type, SubjectID: subject.ID})
	if err != nil {
		return 0, fmt.Errorf("library: own follow of %s %d: %w", subject.Type, subject.ID, err)
	}
	return newest, nil
}

// WatchedElsewhere says another connection agreed the subject is monitored.
func (l ArrLinks) WatchedElsewhere(ctx context.Context, instanceID int64, subject Subject) (bool, error) {
	watching, err := librarydb.New(l.store.Read()).CountArrLinksWatching(ctx, librarydb.CountArrLinksWatchingParams{
		LocalKind: subject.Type, LocalID: subject.ID, InstanceID: instanceID,
	})
	if err != nil {
		return false, fmt.Errorf("library: watchers of %s %d: %w", subject.Type, subject.ID, err)
	}
	return watching > 0, nil
}
