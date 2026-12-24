package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// BlocklistReason says why a release must not be re-grabbed
// (blocklisted_release.reason, section 10.11).
type BlocklistReason string

// The reasons Go writes to blocklisted_release.reason.
const (
	BlocklistDownloadFailed BlocklistReason = "DOWNLOAD_FAILED"
	BlocklistStalled        BlocklistReason = "STALLED"
	BlocklistImportFailed   BlocklistReason = "IMPORT_FAILED"
	BlocklistRejectedWorse  BlocklistReason = "REJECTED_WORSE"
	// BlocklistGoneAtIndexer is a release its indexer stopped serving (404, 410, an item-gone answer): not a failed download.
	BlocklistGoneAtIndexer BlocklistReason = "GONE_AT_INDEXER"
	// BlocklistManual is what ADR-53's own "remove and block" action uses --
	// FAKE is recorded on blocked_content instead; this row just stops the
	// same release from being re-grabbed.
	BlocklistManual BlocklistReason = "MANUAL"
	// BlocklistCorrupt is a release whose own file list refutes it.
	BlocklistCorrupt BlocklistReason = "CORRUPT"
)

// BlocklistSource says who created the entry: an automatic one is a fact, never a judgement (section 10.11), and only a user source can feed ADR-45 reputation, via blocked_content reason=FAKE.
type BlocklistSource string

// The two sources blocklisted_release.source accepts.
const (
	BlocklistSourceAuto BlocklistSource = "auto"
	BlocklistSourceUser BlocklistSource = "user"
)

// ErrNoBlocklistKey reports an entry with neither a guid nor a content hash
// -- the same guard the table's own CHECK constraint enforces.
var ErrNoBlocklistKey = errors.New("blocklisted_release: guid or content_hash is required")

// BlocklistEntry is one blocklisted_release row: a release that must not be
// re-grabbed, matched by indexer guid or by content hash (section 10.11).
type BlocklistEntry struct {
	ID            int64
	IndexerID     *int64
	GUID          string
	ContentHash   string
	Title         string
	DesiredItemID *int64
	Reason        BlocklistReason
	DetailJSON    string
	Source        BlocklistSource
	ExpiresAt     *int64
	CreatedAt     int64
}

// NewBlocklistEntry is what Create needs. ExpiresAt nil means permanent --
// only an automatic entry should ever set one (section 10.11).
type NewBlocklistEntry struct {
	IndexerID     *int64
	GUID          string
	ContentHash   string
	Title         string
	DesiredItemID *int64
	Reason        BlocklistReason
	DetailJSON    string
	Source        BlocklistSource
	ExpiresAt     *int64
	CreatedAt     int64
}

// BlocklistStore is section 10.11's own repository, over one open library
// store.
type BlocklistStore struct{ store *store.Store }

// NewBlocklistStore builds it over an open library store.
func NewBlocklistStore(opened *store.Store) BlocklistStore { return BlocklistStore{store: opened} }

// Create records a blocklist entry.
func (b BlocklistStore) Create(ctx context.Context, req NewBlocklistEntry) (BlocklistEntry, error) {
	if req.GUID == "" && req.ContentHash == "" {
		return BlocklistEntry{}, ErrNoBlocklistKey
	}

	var row librarydb.BlocklistedRelease
	err := b.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		var writeErr error
		row, writeErr = librarydb.New(tx).BlocklistRelease(ctx, librarydb.BlocklistReleaseParams{
			IndexerID: nullInt64(req.IndexerID), Guid: nullString(req.GUID),
			ContentHash: nullString(req.ContentHash), Title: req.Title,
			DesiredItemID: nullInt64(req.DesiredItemID), Reason: string(req.Reason),
			DetailJson: nullString(req.DetailJSON), Source: string(req.Source),
			ExpiresAt: nullInt64(req.ExpiresAt), CreatedAt: req.CreatedAt,
		})
		return writeErr
	})
	if err != nil {
		return BlocklistEntry{}, fmt.Errorf("blocklisted_release: create: %w", err)
	}
	return blocklistEntryFromRow(row), nil
}

// BlocksByCode counts itemID's unexpired entries whose record carries code.
func (b BlocklistStore) BlocksByCode(ctx context.Context, itemID int64, code string, now int64) (int64, error) {
	count, err := librarydb.New(b.store.Read()).CountBlocksByCode(ctx, librarydb.CountBlocksByCodeParams{
		DesiredItemID: sql.NullInt64{Int64: itemID, Valid: true}, Now: sql.NullInt64{Int64: now, Valid: true}, Code: code,
	})
	if err != nil {
		return 0, fmt.Errorf("blocklisted_release: count %s blocks: %w", code, err)
	}
	return count, nil
}

// IsBlocked is the pipeline's own check (section 10.11), between dedupe and
// evaluate: matched by indexer guid or by content hash, unexpired only.
func (b BlocklistStore) IsBlocked(ctx context.Context, indexerID *int64, guid, contentHash string, now int64) (bool, error) {
	blocked, err := librarydb.New(b.store.Read()).IsBlocklisted(ctx, librarydb.IsBlocklistedParams{
		Now: sql.NullInt64{Int64: now, Valid: true}, IndexerID: nullInt64(indexerID),
		Guid: nullString(guid), ContentHash: nullString(contentHash),
	})
	if err != nil {
		return false, fmt.Errorf("blocklisted_release: is blocked: %w", err)
	}
	return blocked > 0, nil
}

// BlockedAmong answers which of guids indexerID has blocklisted, unexpired only: the pipeline's check for a whole result list.
func (b BlocklistStore) BlockedAmong(ctx context.Context, indexerID int64, guids []string, now int64) (map[string]bool, error) {
	blocked := map[string]bool{}
	asked := make([]sql.NullString, 0, len(guids))
	for _, guid := range guids {
		if guid != "" {
			asked = append(asked, sql.NullString{String: guid, Valid: true})
		}
	}
	if len(asked) == 0 {
		return blocked, nil
	}
	found, err := librarydb.New(b.store.Read()).BlockedGuidsAmong(ctx, librarydb.BlockedGuidsAmongParams{
		IndexerID: sql.NullInt64{Int64: indexerID, Valid: true}, Guids: asked, Now: sql.NullInt64{Int64: now, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("blocklisted_release: blocked among: %w", err)
	}
	for _, guid := range found {
		blocked[guid.String] = true
	}
	return blocked, nil
}

// List pages through every entry, oldest first.
func (b BlocklistStore) List(ctx context.Context, afterID, pageSize int64) ([]BlocklistEntry, error) {
	rows, err := librarydb.New(b.store.Read()).ListBlocklist(ctx, librarydb.ListBlocklistParams{
		AfterID: afterID, PageSize: pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("blocklisted_release: list: %w", err)
	}
	entries := make([]BlocklistEntry, len(rows))
	for i, row := range rows {
		entries[i] = blocklistEntryFromRow(row)
	}
	return entries, nil
}

// BlockRefusedFileList blocks a release its own file list refutes; detail is the structured record of why.
func (b BlocklistStore) BlockRefusedFileList(ctx context.Context, indexerID int64, guid, title string, itemID int64, detail string, at int64) error {
	err := b.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).BlockRefusedFileList(ctx, librarydb.BlockRefusedFileListParams{
			IndexerID: nullInt64(&indexerID), Guid: nullString(guid), Title: title, DesiredItemID: nullInt64(&itemID),
			DetailJson: nullString(detail), CreatedAt: at,
		})
	})
	if err != nil {
		return fmt.Errorf("blocklisted_release: block a refused file list: %w", err)
	}
	return nil
}

// Allowed says a person took this listing's file-list block off, so its list is not judged again.
func (b BlocklistStore) Allowed(ctx context.Context, indexerID int64, guid string) (bool, error) {
	count, err := librarydb.New(b.store.Read()).CountAllowedReleases(ctx, librarydb.CountAllowedReleasesParams{IndexerID: indexerID, Guid: guid})
	if err != nil {
		return false, fmt.Errorf("allowed_release: %w", err)
	}
	return count > 0, nil
}

// Remove deletes an entry outright.
func (b BlocklistStore) Remove(ctx context.Context, id int64) error {
	err := b.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.AllowRefusedRelease(ctx, id); err != nil {
			return err
		}
		return queries.RemoveFromBlocklist(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("blocklisted_release: remove %d: %w", id, err)
	}
	return nil
}

// PurgeExpired removes every entry whose expiry has passed -- auto entries
// may expire because indexers repair things; manual ones never do.
func (b BlocklistStore) PurgeExpired(ctx context.Context, now int64) error {
	err := b.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).PurgeExpiredBlocklist(ctx, sql.NullInt64{Int64: now, Valid: true})
	})
	if err != nil {
		return fmt.Errorf("blocklisted_release: purge expired: %w", err)
	}
	return nil
}

func blocklistEntryFromRow(row librarydb.BlocklistedRelease) BlocklistEntry {
	return BlocklistEntry{
		ID: row.ID, IndexerID: int64Ptr(row.IndexerID), GUID: row.Guid.String,
		ContentHash: row.ContentHash.String, Title: row.Title, DesiredItemID: int64Ptr(row.DesiredItemID),
		Reason: BlocklistReason(row.Reason), DetailJSON: row.DetailJson.String,
		Source: BlocklistSource(row.Source), ExpiresAt: int64Ptr(row.ExpiresAt), CreatedAt: row.CreatedAt,
	}
}
