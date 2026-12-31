package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// SharedField is one stored value of a work.
type SharedField struct {
	Field, Provider string
	// Value is nil where the source said there is none.
	Value     *string
	FetchedAt int64
}

// SharedWork is what a paired instance is told of a work.
type SharedWork struct {
	// Files is how many files the library holds of it.
	Files int
	// FilesAt is when the newest of them was attached.
	FilesAt     int64
	ID          int64
	MediaType   string
	Title       string
	Year        int
	ExternalIDs map[string]string
	Monitored   bool
	Fields      []SharedField
	Tags        []string
	Parts       []SharedPart
}

// SharedPart is one part of a work and whether it is monitored.
type SharedPart struct {
	ID          int64
	Ref         string
	ExternalIDs map[string]string
	Monitored   bool
}

// Parts lists the parts of these works, by work.
func (p Peers) Parts(ctx context.Context, workIDs []int64) (map[int64][]SharedPart, error) {
	raw, err := jsonList(workIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(p.store.Read()).ListPartsOfWorks(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("library: shared parts: %w", err)
	}
	parts := map[int64][]SharedPart{}
	for _, row := range rows {
		own := parts[row.WorkID]
		if len(own) == 0 || own[len(own)-1].ID != row.ID {
			own = append(own, SharedPart{ID: row.ID, Ref: row.MediaRef, ExternalIDs: map[string]string{}, Monitored: row.Monitored != 0})
		}
		if row.Provider.Valid {
			own[len(own)-1].ExternalIDs[row.Provider.String] = row.ExternalID.String
		}
		parts[row.WorkID] = own
	}
	return parts, nil
}

// Changed lists the works of a library that changed after a place in the log, oldest first.
func (p Peers) Changed(ctx context.Context, categoryID, after, limit int64) (works []int64, seqs []int64, err error) {
	if _, err := NewChangeLog(p.store).Number(ctx); err != nil {
		return nil, nil, err
	}
	rows, err := librarydb.New(p.store.Read()).ListChangedWorks(ctx, librarydb.ListChangedWorksParams{After: after, CategoryID: categoryID, Page: limit})
	if err != nil {
		return nil, nil, fmt.Errorf("library: changes of library %d: %w", categoryID, err)
	}
	for _, row := range rows {
		works, seqs = append(works, row.WorkID), append(seqs, row.Seq)
	}
	return works, seqs, nil
}

// SharedWorks describes the works of these ids that the library holds.
func (p Peers) SharedWorks(ctx context.Context, categoryID int64, ids []int64) ([]SharedWork, error) {
	queries := librarydb.New(p.store.Read())
	raw, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	rows, err := queries.ListSharedWorks(ctx, librarydb.ListSharedWorksParams{CategoryID: categoryID, Ids: raw})
	if err != nil {
		return nil, fmt.Errorf("library: shared works: %w", err)
	}
	works := make([]SharedWork, len(rows))
	at := map[int64]*SharedWork{}
	held := make([]int64, len(rows))
	for i, row := range rows {
		works[i] = SharedWork{ID: row.ID, MediaType: row.MediaType, Title: row.CanonicalTitle, Year: int(row.Year.Int64), Monitored: row.Monitored != 0, Files: int(row.Files), FilesAt: row.FilesAt, ExternalIDs: map[string]string{}}
		at[row.ID], held[i] = &works[i], row.ID
	}
	heldRaw, err := jsonList(held)
	if err != nil {
		return nil, err
	}
	external, err := queries.ListWorkExternalIDsOfWorks(ctx, heldRaw)
	if err != nil {
		return nil, fmt.Errorf("library: shared works: %w", err)
	}
	for _, row := range external {
		at[row.WorkID].ExternalIDs[row.Provider] = row.ExternalID
	}
	fields, err := queries.ListWorkFieldsOf(ctx, heldRaw)
	if err != nil {
		return nil, fmt.Errorf("library: shared works: %w", err)
	}
	for _, row := range fields {
		field := SharedField{Field: row.Field, Provider: row.Provider, FetchedAt: row.FetchedAt}
		if row.Value.Valid {
			value := row.Value.String
			field.Value = &value
		}
		at[row.WorkID].Fields = append(at[row.WorkID].Fields, field)
	}
	parts, err := p.Parts(ctx, held)
	if err != nil {
		return nil, err
	}
	for id, own := range parts {
		at[id].Parts = own
	}
	tags, err := queries.ListUserTagNamesOfWorks(ctx, heldRaw)
	if err != nil {
		return nil, fmt.Errorf("library: shared works: %w", err)
	}
	for _, row := range tags {
		at[row.SubjectID].Tags = append(at[row.SubjectID].Tags, row.Name)
	}
	return works, nil
}

// Followed lists the provider ids of the people followed in a library.
func (p Peers) Followed(ctx context.Context, categoryID int64) ([]map[string]string, error) {
	rows, err := librarydb.New(p.store.Read()).ListFollowedPeople(ctx, sql.NullInt64{Int64: categoryID, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("library: followed in library %d: %w", categoryID, err)
	}
	var people []map[string]string
	last := int64(0)
	for _, row := range rows {
		if row.PersonID != last {
			people, last = append(people, map[string]string{}), row.PersonID
		}
		people[len(people)-1][row.Provider] = row.ExternalID
	}
	return people, nil
}

// LocalWorks is the works of a media type that any of the ids name, and those of them the library holds.
func (p Peers) LocalWorks(ctx context.Context, mediaType string, externalIDs map[string]string, categoryID int64) (all, held []int64, err error) {
	queries := librarydb.New(p.store.Read())
	found := map[int64]bool{}
	for _, provider := range slices.Sorted(maps.Keys(externalIDs)) {
		ids, err := queries.ListWorkExternalIDsByType(ctx, librarydb.ListWorkExternalIDsByTypeParams{Provider: provider, ExternalID: externalIDs[provider], MediaType: mediaType})
		if err != nil {
			return nil, nil, fmt.Errorf("library: local works: %w", err)
		}
		for _, id := range ids {
			found[id] = true
		}
	}
	all = slices.Sorted(maps.Keys(found))
	for _, id := range all {
		items, err := p.ItemsOfWork(ctx, id, categoryID)
		if err != nil {
			return nil, nil, err
		}
		if len(items) > 0 {
			held = append(held, id)
		}
	}
	return all, held, nil
}

// ItemsOfWork is a work's wanted items in a library.
func (p Peers) ItemsOfWork(ctx context.Context, workID, categoryID int64) ([]int64, error) {
	ids, err := librarydb.New(p.store.Read()).ListWorkItemsInLibrary(ctx, librarydb.ListWorkItemsInLibraryParams{WorkID: workID, CategoryID: categoryID})
	if err != nil {
		return nil, fmt.Errorf("library: items of work %d: %w", workID, err)
	}
	return ids, nil
}

// ItemsToAskAgain pages the items of a library paired with a peer that still lack files and have none waiting for the import or refused.
func (p Peers) ItemsToAskAgain(ctx context.Context, peerID, categoryID, afterID, limit int64) ([]int64, error) {
	ids, err := librarydb.New(p.store.Read()).ListItemsToAskPeersAgain(ctx, librarydb.ListItemsToAskPeersAgainParams{
		CategoryID: categoryID, PeerID: peerID, AfterID: afterID, Page: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("library: items to ask paired instances again: %w", err)
	}
	return ids, nil
}

// PeerWorkLink is what is remembered of one work of a paired instance.
type PeerWorkLink struct {
	// WorkID is 0 once the local work is gone.
	WorkID, TheirSeq int64
	Declined         bool
	TheirMonitored   bool
	// TheirFiles is how many files the peer had of it when last seen.
	TheirFiles int
	// TheirFilesAt is when the newest was attached there; -1 before it was first seen.
	TheirFilesAt int64
	// TheirPartsOff are the peer's parts not monitored when last seen; nil before its parts were first seen.
	TheirPartsOff []string
}

// PeerWork is the link of a peer's work, when it was synced before.
func (p Peers) PeerWork(ctx context.Context, peerID, peerWorkID int64) (PeerWorkLink, bool, error) {
	row, err := librarydb.New(p.store.Read()).GetPeerWork(ctx, librarydb.GetPeerWorkParams{PeerID: peerID, PeerWorkID: peerWorkID})
	if errors.Is(err, sql.ErrNoRows) {
		return PeerWorkLink{}, false, nil
	}
	if err != nil {
		return PeerWorkLink{}, false, fmt.Errorf("library: peer work %d of %d: %w", peerWorkID, peerID, err)
	}
	link := PeerWorkLink{WorkID: row.WorkID.Int64, TheirSeq: row.TheirSeq, Declined: row.DeclinedAt.Valid, TheirMonitored: row.TheirMonitored != 0, TheirFilesAt: row.TheirFilesAt}
	if row.TheirPartsOff != "" {
		if err := json.Unmarshal([]byte(row.TheirPartsOff), &link.TheirPartsOff); err != nil {
			return PeerWorkLink{}, false, fmt.Errorf("library: peer work %d of %d: parts: %w", peerWorkID, peerID, err)
		}
	}
	return link, true, nil
}

// SetPeerWork remembers a peer's work; a declined one keeps the time it was first seen declined.
func (p Peers) SetPeerWork(ctx context.Context, peerID, peerWorkID int64, link PeerWorkLink, at int64) error {
	declined := sql.NullInt64{}
	if link.Declined {
		declined = sql.NullInt64{Int64: at, Valid: true}
	}
	monitored := int64(0)
	if link.TheirMonitored {
		monitored = 1
	}
	partsOff := ""
	if link.TheirPartsOff != nil {
		encoded, err := json.Marshal(link.TheirPartsOff)
		if err != nil {
			return err
		}
		partsOff = string(encoded)
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetPeerWork(ctx, librarydb.SetPeerWorkParams{PeerID: peerID, PeerWorkID: peerWorkID,
			WorkID: sql.NullInt64{Int64: link.WorkID, Valid: link.WorkID != 0}, TheirSeq: link.TheirSeq, DeclinedAt: declined, SyncedAt: at, TheirMonitored: monitored, TheirPartsOff: partsOff, TheirFiles: int64(link.TheirFiles), TheirFilesAt: link.TheirFilesAt})
	})
	if err != nil {
		return fmt.Errorf("library: keep peer work %d of %d: %w", peerWorkID, peerID, err)
	}
	return nil
}

// Merge takes over a peer's values and tags for one work: the newer statement of a source wins, nothing is removed, and
// monitor turns the library's items of the work on.
func (p Peers) Merge(ctx context.Context, workID, categoryID int64, fields []SharedField, tags []string, monitor bool) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		have, err := queries.ListWorkFields(ctx, workID)
		if err != nil {
			return err
		}
		var rows []librarydb.SetWorkFieldParams
		for _, field := range NewerFields(sharedFields(have), fields) {
			row := librarydb.SetWorkFieldParams{WorkID: workID, Field: field.Field, Provider: field.Provider, FetchedAt: field.FetchedAt}
			if field.Value != nil {
				row.Value = sql.NullString{String: *field.Value, Valid: true}
			}
			rows = append(rows, row)
		}
		if len(rows) > 0 {
			if err := writeWorkFields(ctx, queries, workID, rows...); err != nil {
				return err
			}
		}
		for _, name := range tags {
			ids, err := userTag(ctx, queries, "", name)
			if errors.Is(err, ErrTagName) {
				continue
			}
			if err != nil {
				return fmt.Errorf("tag %q: %w", name, err)
			}
			for _, id := range ids {
				if err := queries.AssignTag(ctx, librarydb.AssignTagParams{TagID: id, SubjectType: "work", SubjectID: workID, Source: userTagSource}); err != nil {
					return err
				}
			}
		}
		if !monitor {
			return nil
		}
		return queries.MonitorWorkInLibrary(ctx, librarydb.MonitorWorkInLibraryParams{WorkID: workID, CategoryID: categoryID})
	})
	if err != nil {
		return fmt.Errorf("library: merge into work %d: %w", workID, err)
	}
	return nil
}

func sharedFields(rows []librarydb.WorkField) []SharedField {
	fields := make([]SharedField, len(rows))
	for at, row := range rows {
		fields[at] = SharedField{Field: row.Field, Provider: row.Provider, FetchedAt: row.FetchedAt}
		if row.Value.Valid {
			value := row.Value.String
			fields[at].Value = &value
		}
	}
	return fields
}

// NewerFields is what of theirs says something this side has not: a source's value it lacks, or a newer and other one.
func NewerFields(ours, theirs []SharedField) []SharedField {
	type key struct{ field, provider string }
	have := map[key]SharedField{}
	for _, one := range ours {
		have[key{one.Field, one.Provider}] = one
	}
	var newer []SharedField
	for _, one := range theirs {
		mine, known := have[key{one.Field, one.Provider}]
		same := known && (mine.Value == nil) == (one.Value == nil) && (mine.Value == nil || *mine.Value == *one.Value)
		if !known || (!same && one.FetchedAt > mine.FetchedAt) {
			newer = append(newer, one)
		}
	}
	return newer
}

// Newest is the latest place in the change log of a library.
func (p Peers) Newest(ctx context.Context, categoryID int64) (int64, error) {
	if _, err := NewChangeLog(p.store).Number(ctx); err != nil {
		return 0, err
	}
	seq, err := librarydb.New(p.store.Read()).NewestChange(ctx, categoryID)
	if err != nil {
		return 0, fmt.Errorf("library: newest change of library %d: %w", categoryID, err)
	}
	return seq, nil
}

// TookFollowed says a person of a paired instance was taken over before, under any of their ids.
func (p Peers) TookFollowed(ctx context.Context, peerID, categoryID int64, externalIDs map[string]string) (bool, error) {
	queries := librarydb.New(p.store.Read())
	for provider, id := range externalIDs {
		count, err := queries.CountPeerFollowed(ctx, librarydb.CountPeerFollowedParams{PeerID: peerID, CategoryID: categoryID, Provider: provider, ExternalID: id})
		if err != nil {
			return false, fmt.Errorf("library: followed of peer %d: %w", peerID, err)
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

// SetTookFollowed remembers it.
func (p Peers) SetTookFollowed(ctx context.Context, peerID, categoryID int64, externalIDs map[string]string) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for provider, id := range externalIDs {
			if err := librarydb.New(tx).SetPeerFollowed(ctx, librarydb.SetPeerFollowedParams{PeerID: peerID, CategoryID: categoryID, Provider: provider, ExternalID: id}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: followed of peer %d: %w", peerID, err)
	}
	return nil
}

// RemovedByPerson says a person took a work of one of these ids out of a library, whether or not a peer was known then.
func (p Peers) RemovedByPerson(ctx context.Context, categoryID int64, externalIDs map[string]string) (bool, error) {
	queries := librarydb.New(p.store.Read())
	for provider, id := range externalIDs {
		count, err := queries.CountRemovedByPerson(ctx, librarydb.CountRemovedByPersonParams{CategoryID: categoryID, Provider: provider, ExternalID: id})
		if err != nil {
			return false, fmt.Errorf("library: removed from library %d: %w", categoryID, err)
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

// removalPage is how many removals one answer carries.
const removalPage = 200

// Removal is a work a person removed from a library, by its provider ids.
type Removal struct {
	Seq         int64
	ExternalIDs map[string]string
}

// Removals lists what people removed from a library after a place in the log, oldest first.
func (p Peers) Removals(ctx context.Context, categoryID, after int64) ([]Removal, error) {
	rows, err := librarydb.New(p.store.Read()).ListWorkGone(ctx, librarydb.ListWorkGoneParams{After: after, CategoryID: categoryID, Page: removalPage})
	if err != nil {
		return nil, fmt.Errorf("library: removals of library %d: %w", categoryID, err)
	}
	removals := make([]Removal, len(rows))
	for at, row := range rows {
		var ids []struct {
			Provider string `json:"provider"`
			ID       string `json:"id"`
		}
		if err := json.Unmarshal([]byte(row.ExternalIdsJson), &ids); err != nil {
			return nil, fmt.Errorf("library: removal %d: %w", row.Seq, err)
		}
		removals[at] = Removal{Seq: row.Seq, ExternalIDs: map[string]string{}}
		for _, id := range ids {
			removals[at].ExternalIDs[id.Provider] = id.ID
		}
	}
	return removals, nil
}

// Removable says a work may follow a peer's removal: it is paired with that peer and in no other library.
func (p Peers) Removable(ctx context.Context, peerID, workID, categoryID int64) (bool, error) {
	queries := librarydb.New(p.store.Read())
	paired, err := queries.CountPeerWorkOfWork(ctx, librarydb.CountPeerWorkOfWorkParams{PeerID: peerID, WorkID: sql.NullInt64{Int64: workID, Valid: true}})
	if err != nil || paired == 0 {
		return false, wrapRemoval(workID, err)
	}
	libraries, err := queries.ListWorkLibraries(ctx, workID)
	if err != nil {
		return false, wrapRemoval(workID, err)
	}
	return len(libraries) == 1 && libraries[0] == categoryID, nil
}

// Follow removes a work as a peer did through remove, leaving no mark of a person's removal behind.
func (p Peers) Follow(ctx context.Context, peerID, workID int64, remove func() error) error {
	var before int64
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		var err error
		if before, err = queries.NewestGone(ctx); err != nil {
			return err
		}
		// Forgotten first: the removal would mark the link declined.
		return queries.DropPeerWorkOfWork(ctx, librarydb.DropPeerWorkOfWorkParams{PeerID: peerID, WorkID: sql.NullInt64{Int64: workID, Valid: true}})
	})
	if err != nil {
		return wrapRemoval(workID, err)
	}
	if err := remove(); err != nil {
		return err
	}
	return wrapRemoval(workID, p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UnmarkFollowedRemoval(ctx, before)
	}))
}

// PruneRemovals forgets removals older than before.
func (p Peers) PruneRemovals(ctx context.Context, before int64) error {
	for {
		var removed int64
		err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			var err error
			removed, err = librarydb.New(tx).PruneWorkGone(ctx, librarydb.PruneWorkGoneParams{Before: before, Page: changeChunk})
			return err
		})
		if err != nil {
			return fmt.Errorf("library: prune removals: %w", err)
		}
		if removed < changeChunk {
			return nil
		}
	}
}

func wrapRemoval(workID int64, err error) error {
	if err != nil {
		return fmt.Errorf("library: follow the removal of work %d: %w", workID, err)
	}
	return nil
}

// RemovalHold is a wave of a peer's removals waiting for a person.
type RemovalHold struct {
	PeerID, CategoryID, PeerCategoryID int64
	// Works is how many works held here it would remove; Through is the last removal it covers.
	Works, Through int64
	// Decision is empty while nobody answered, then "remove" or "keep".
	Decision string
}

// The answers to a held wave.
const (
	HoldRemove = "remove"
	HoldKeep   = "keep"
)

// RemovalHoldOf is the held wave of a pair, when there is one.
func (p Peers) RemovalHoldOf(ctx context.Context, peerID, categoryID, peerCategoryID int64) (RemovalHold, bool, error) {
	row, err := librarydb.New(p.store.Read()).GetPeerRemovalHold(ctx, librarydb.GetPeerRemovalHoldParams{PeerID: peerID, CategoryID: categoryID, PeerCategoryID: peerCategoryID})
	if errors.Is(err, sql.ErrNoRows) {
		return RemovalHold{}, false, nil
	}
	if err != nil {
		return RemovalHold{}, false, fmt.Errorf("library: held removals of peer %d: %w", peerID, err)
	}
	return RemovalHold{PeerID: peerID, CategoryID: categoryID, PeerCategoryID: peerCategoryID, Works: row.Works, Through: row.ThroughSeq, Decision: row.Decision}, true, nil
}

// SetRemovalHold keeps a wave for a person.
func (p Peers) SetRemovalHold(ctx context.Context, hold RemovalHold) error {
	return p.writeHold(ctx, hold.PeerID, func(ctx context.Context, queries *librarydb.Queries) error {
		return queries.SetPeerRemovalHold(ctx, librarydb.SetPeerRemovalHoldParams{PeerID: hold.PeerID, CategoryID: hold.CategoryID,
			PeerCategoryID: hold.PeerCategoryID, Works: hold.Works, ThroughSeq: hold.Through, Decision: hold.Decision})
	})
}

// DecideRemovals answers a held wave; false is that none waits.
func (p Peers) DecideRemovals(ctx context.Context, peerID, categoryID, peerCategoryID int64, decision string) (bool, error) {
	var changed int64
	err := p.writeHold(ctx, peerID, func(ctx context.Context, queries *librarydb.Queries) error {
		var err error
		changed, err = queries.DecidePeerRemovalHold(ctx, librarydb.DecidePeerRemovalHoldParams{Decision: decision, PeerID: peerID, CategoryID: categoryID, PeerCategoryID: peerCategoryID})
		return err
	})
	return changed > 0, err
}

// ClearRemovalHold forgets a pair's held wave.
func (p Peers) ClearRemovalHold(ctx context.Context, peerID, categoryID, peerCategoryID int64) error {
	return p.writeHold(ctx, peerID, func(ctx context.Context, queries *librarydb.Queries) error {
		return queries.DeletePeerRemovalHold(ctx, librarydb.DeletePeerRemovalHoldParams{PeerID: peerID, CategoryID: categoryID, PeerCategoryID: peerCategoryID})
	})
}

// HeldRemovals lists the waves nobody answered yet.
func (p Peers) HeldRemovals(ctx context.Context) ([]RemovalHold, error) {
	rows, err := librarydb.New(p.store.Read()).ListPeerRemovalHolds(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: held removals: %w", err)
	}
	holds := make([]RemovalHold, len(rows))
	for at, row := range rows {
		holds[at] = RemovalHold{PeerID: row.PeerID, CategoryID: row.CategoryID, PeerCategoryID: row.PeerCategoryID, Works: row.Works}
	}
	return holds, nil
}

// Unpair forgets that a work is a peer's too, so its removals there no longer reach it.
func (p Peers) Unpair(ctx context.Context, peerID, workID int64) error {
	return p.writeHold(ctx, peerID, func(ctx context.Context, queries *librarydb.Queries) error {
		return queries.DropPeerWorkOfWork(ctx, librarydb.DropPeerWorkOfWorkParams{PeerID: peerID, WorkID: sql.NullInt64{Int64: workID, Valid: true}})
	})
}

func (p Peers) writeHold(ctx context.Context, peerID int64, write func(context.Context, *librarydb.Queries) error) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error { return write(ctx, librarydb.New(tx)) })
	if err != nil {
		return fmt.Errorf("library: held removals of peer %d: %w", peerID, err)
	}
	return nil
}

// watchPage is how many works one answer of watch rows covers.
const watchPage = 200

// WatchRow is what a media server user here played of a work, with the work's provider ids.
type WatchRow struct {
	ServerID     int64
	ServerUserID string
	WorkID       int64
	ExternalIDs  map[string]string
	MediaRef     string
	Played       bool
	PlayCount    int64
	PositionMS   int64
	DurationMS   int64
	LastPlayedAt int64
	UpdatedAt    int64
}

// Watched answers every media server row of the next works, after a work id, that changed since; next is 0 at the end.
func (p Peers) Watched(ctx context.Context, categoryID, since, after int64) (rows []WatchRow, next int64, err error) {
	queries := librarydb.New(p.store.Read())
	works, err := queries.ListWatchedWorkIDs(ctx, librarydb.ListWatchedWorkIDsParams{After: after, Since: since, CategoryID: categoryID, Page: watchPage})
	if err != nil || len(works) == 0 {
		return nil, 0, wrapWatch(categoryID, err)
	}
	raw, err := jsonList(works)
	if err != nil {
		return nil, 0, err
	}
	external, err := queries.ListWorkExternalIDsOfWorks(ctx, raw)
	if err != nil {
		return nil, 0, wrapWatch(categoryID, err)
	}
	ids := map[int64]map[string]string{}
	for _, one := range external {
		if ids[one.WorkID] == nil {
			ids[one.WorkID] = map[string]string{}
		}
		ids[one.WorkID][one.Provider] = one.ExternalID
	}
	found, err := queries.ListWatchRowsOfWorks(ctx, raw)
	if err != nil {
		return nil, 0, wrapWatch(categoryID, err)
	}
	for _, one := range found {
		rows = append(rows, WatchRow{ServerID: one.ServerID, ServerUserID: one.ServerUserID, WorkID: one.WorkID, ExternalIDs: ids[one.WorkID],
			MediaRef: one.MediaRef, Played: one.Played != 0, PlayCount: one.PlayCount, PositionMS: one.PositionMs, DurationMS: one.DurationMs,
			LastPlayedAt: one.LastPlayedAt.Int64, UpdatedAt: one.UpdatedAt})
	}
	if len(works) == watchPage {
		next = works[len(works)-1]
	}
	return rows, next, nil
}

// PartByRef is a work's part by its media reference.
func (p Peers) PartByRef(ctx context.Context, workID int64, mediaRef string) (int64, bool, error) {
	id, err := librarydb.New(p.store.Read()).GetWorkPartByRef(ctx, librarydb.GetWorkPartByRefParams{WorkID: workID, MediaRef: mediaRef})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("library: part %s of work %d: %w", mediaRef, workID, err)
	}
	return id, true, nil
}

func wrapWatch(categoryID int64, err error) error {
	if err != nil {
		return fmt.Errorf("library: watch state of library %d: %w", categoryID, err)
	}
	return nil
}

// Fetched counts the files taken from a peer.
func (p Peers) Fetched(ctx context.Context, peerID int64) (files, bytes int64, err error) {
	row, err := librarydb.New(p.store.Read()).SumPeerFetched(ctx, peerID)
	if err != nil {
		return 0, 0, fmt.Errorf("library: fetched from peer %d: %w", peerID, err)
	}
	return row.Files, row.Bytes, nil
}

// ToCome counts the files still to come from a peer.
func (p Peers) ToCome(ctx context.Context, peerID int64) (int64, error) {
	open, err := librarydb.New(p.store.Read()).CountOpenPeerFetches(ctx, peerID)
	if err != nil {
		return 0, fmt.Errorf("library: open fetches of peer %d: %w", peerID, err)
	}
	return open, nil
}

// PairFetches is what one peer has sent for a library's items and what is still to come.
type PairFetches struct{ Files, Bytes, Pending, Failed int64 }

// CountPairFetches counts the files one peer has sent for a library's items and those still to come.
func (p Peers) CountPairFetches(ctx context.Context, peerID, categoryID int64) (PairFetches, error) {
	row, err := librarydb.New(p.store.Read()).CountPeerFetchesOfPair(ctx, librarydb.CountPeerFetchesOfPairParams{PeerID: peerID, CategoryID: categoryID})
	if err != nil {
		return PairFetches{}, fmt.Errorf("library: fetches of peer %d: %w", peerID, err)
	}
	return PairFetches{Files: row.Files, Bytes: row.Bytes, Pending: row.Pending, Failed: row.Failed}, nil
}
