package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/origin"
)

// Reason says why a file was recycled (section 5.8's recycle bin.reason
// column).
type Reason string

// The reasons recycle bin.reason accepts.
const (
	ReasonRejectedWorse Reason = "rejected_worse"
	ReasonReplaced      Reason = "replaced"
	ReasonJunk          Reason = "junk"
	ReasonUserDelete    Reason = "user_delete"
	ReasonFailedImport  Reason = "failed_import"
	// ReasonImported is a source archive whose contents are in the library.
	ReasonImported Reason = "imported"
	// ReasonTranscoded is the original of a file that was converted; ReasonTranscodeReverted the converted file a restore put aside.
	ReasonTranscoded        Reason = "transcoded"
	ReasonTranscodeReverted Reason = "transcode_reverted"
	// ReasonUnclaimed is a file in one of Solarr's download categories that no client claimed.
	ReasonUnclaimed Reason = "unclaimed"
	// ReasonColdStorage is a file the paired instance keeps, moved off this one.
	ReasonColdStorage Reason = "cold_storage"
)

// ErrAlreadyRestored reports that a recycle bin entry was already restored
// (or does not exist), so a second restore is refused rather than silently
// re-running.
var ErrAlreadyRestored = errors.New("recycle bin: entry already restored or does not exist")

// ErrRestoreConflict is the original path is occupied now, and restoring would overwrite it (section 10.8: surface the conflict).
var ErrRestoreConflict = errors.New("recycle bin: original path already exists")

// Entry is one recycle bin row.
type Entry struct {
	ID            int64
	OriginalPath  string
	RecycledPath  string
	RootFolderID  *int64
	MediaObjectID *int64
	AcquisitionID *int64
	Reason        Reason
	SizeBytes     int64
	RecycledAt    int64
	ExpiresAt     int64
	RestoredAt    *int64
	// ReplacedByObjectID is the media_object that took the file's place; nil when none did.
	ReplacedByObjectID *int64
	// Actor is the job or user that recycled it, filled by List.
	Actor string
}

// PutRequest is one file to the recycle bin.
type PutRequest struct {
	// RootPath is the root folder's own absolute filesystem path -- recycle bin
	// lives on the same filesystem as its source, one directory per root
	// (section 10.8), so the caller resolves which root this file is under.
	RootPath      string
	OriginalPath  string
	RootFolderID  *int64
	MediaObjectID *int64
	AcquisitionID *int64
	Reason        Reason
	// Retain is how long this entry survives before Sweep purges it -- the
	// caller's own config.yaml recycle bin.retain (section 10.8), passed in
	// rather than read from settings.db by this type.
	Retain time.Duration
	// RemoveEmptyFolders removes the folders the move left empty, up to the root (a library's
	// "Delete empty folders", Sonarr's).
	RemoveEmptyFolders bool
	// ReplacedByObjectID is the media_object that took the file's place, so reverting its import can bring this one back.
	ReplacedByObjectID *int64
}

// RecycleBin is section 10.8: nothing is deleted directly; files move into a same-filesystem, time- and space-bounded bin, restorable with provenance, until Sweep or Purge. It does not read settings.db (ADR-25): callers pass the root path and retention policy.
type RecycleBin struct {
	store *store.Store
	fsys  fsx.FS
	clock clock.Clock
	// online says whether a root folder is reachable; nil takes every root for online.
	online func(rootFolderID int64) bool
	// recycled runs after a file went into the bin; nil does nothing.
	recycled func(ctx context.Context, entry Entry)
	// onDisk is the sweep's turn on a disk, set for one Sweep from its config.
	onDisk func(ctx context.Context, paths []string, fn func() error) error
}

// WithOnRecycled returns the bin telling recycled after every file it takes, for the media servers.
func (q RecycleBin) WithOnRecycled(recycled func(ctx context.Context, entry Entry)) RecycleBin {
	q.recycled = recycled
	return q
}

// ErrRootOffline reports an entry whose root folder is not reachable (a disk not mounted, a share down): its file may
// well still be there, so it is neither purged nor forgotten.
var ErrRootOffline = errors.New("recycle bin: the entry's root folder is offline")

// WithOnline returns the bin refusing to touch the files of roots online reports as unreachable.
func (q RecycleBin) WithOnline(online func(rootFolderID int64) bool) RecycleBin {
	q.online = online
	return q
}

// NewRecycleBin builds it over an open library store.
func NewRecycleBin(opened *store.Store, fsys fsx.FS, cl clock.Clock) RecycleBin {
	return RecycleBin{store: opened, fsys: fsys, clock: cl}
}

// refuseOffline is ErrRootOffline for a root that is not mounted: it answers "no such file" for everything, which a
// caller would take for a file already gone.
func (q RecycleBin) refuseOffline(rootFolderID *int64) error {
	if rootFolderID != nil && q.online != nil && !q.online(*rootFolderID) {
		return fmt.Errorf("%w: root folder %d", ErrRootOffline, *rootFolderID)
	}
	return nil
}

// Put moves one file into the recycle bin and records it.
func (q RecycleBin) Put(ctx context.Context, req PutRequest) (Entry, error) {
	if err := q.refuseOffline(req.RootFolderID); err != nil {
		return Entry{}, fmt.Errorf("recycle %q: %w", req.OriginalPath, err)
	}
	info, err := q.fsys.Lstat(req.OriginalPath)
	if err != nil {
		return Entry{}, fmt.Errorf("recycle bin: stat %q: %w", req.OriginalPath, err)
	}

	dir, err := q.recycleDirectory(req.RootPath)
	if err != nil {
		return Entry{}, err
	}

	// The row first, and its id names the file: no search for a free name, nothing two recyclers can both pick. A file
	// moved without a row would never expire and no screen would show it.
	now := q.clock.Now()
	var row librarydb.RecycleBin
	err = q.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		var writeErr error
		row, writeErr = queries.RecycleBin(ctx, librarydb.RecycleBinParams{
			OriginalPath: req.OriginalPath, RecycledPath: fmt.Sprintf("pending-%016x", rand.Uint64()),
			RootFolderID: nullInt64(req.RootFolderID), MediaObjectID: nullInt64(req.MediaObjectID),
			AcquisitionID: nullInt64(req.AcquisitionID), Reason: string(req.Reason),
			SizeBytes: info.Size, RecycledAt: now.Unix(), ExpiresAt: now.Add(req.Retain).Unix(),
			ReplacedByMediaObjectID: nullInt64(req.ReplacedByObjectID),
		})
		if writeErr != nil {
			return writeErr
		}
		if actor := origin.From(ctx); actor != "" {
			if err := queries.AddRecycleActor(ctx, librarydb.AddRecycleActorParams{RecycleID: row.ID, Actor: actor}); err != nil {
				return err
			}
		}
		row.RecycledPath = filepath.Join(dir, fmt.Sprintf("%d-%s", row.ID, recycledBaseName(req.OriginalPath)))
		return queries.SetRecycleBinPath(ctx, librarydb.SetRecycleBinPathParams{RecycledPath: row.RecycledPath, ID: row.ID})
	})
	if err != nil {
		return Entry{}, fmt.Errorf("recycle bin: record %q: %w", req.OriginalPath, err)
	}
	recycledPath := row.RecycledPath

	if err := relocate(q.fsys, req.OriginalPath, recycledPath, info.Size); err != nil {
		// The row names a file that is not in the bin, so it goes even when the caller has given up.
		_ = q.store.Write(context.WithoutCancel(ctx), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			return librarydb.New(tx).DeleteRecycleBinEntry(ctx, row.ID)
		})
		return Entry{}, fmt.Errorf("recycle bin: move %q to %q: %w", req.OriginalPath, recycledPath, err)
	}

	if req.RemoveEmptyFolders {
		q.removeEmptyFolders(filepath.Dir(req.OriginalPath), req.RootPath)
	}
	entry := recycleBinEntryFromRow(row)
	if q.recycled != nil {
		q.recycled(ctx, entry)
	}
	return entry, nil
}

// relocate renames, and across filesystems copies, verifies and only then unlinks: nothing is deleted directly
// (user, 2026-10-24, replacing section 10.8's direct delete).
func relocate(fsys fsx.FS, from, to string, sizeBytes int64) error {
	err := fsys.Rename(from, to)
	if err == nil || !errors.Is(err, syscall.EXDEV) {
		return err
	}
	// A recycle must finish once begun, so it takes no cancel.
	if _, err := mover.PlaceOne(context.Background(), fsys, from, to, sizeBytes, []mover.PlaceMethod{mover.PlaceCopy}); err != nil {
		return err
	}
	if err := fsys.Remove(from); err != nil {
		// Two copies would leave the bin claiming a file that is still in place.
		_ = fsys.Remove(to)
		return fmt.Errorf("remove %q after a verified copy: %w", from, err)
	}
	return nil
}

// removeEmptyFolders removes folder and its emptied parents, never rootPath itself. Removing a
// folder that still holds anything fails, which is what stops it.
func (q RecycleBin) removeEmptyFolders(folder, rootPath string) {
	root := filepath.Clean(rootPath)
	for folder = filepath.Clean(folder); folder != root && fsx.Within(root, folder); folder = filepath.Dir(folder) {
		if err := q.fsys.Remove(folder); err != nil {
			return
		}
	}
}

// RecycleBinDirectory is where each root keeps its recycle bin; a scan never treats it as library.
const RecycleBinDirectory = "recycle-bin"

// LegacyRecycleBinDirectory is the name before 2026-09-25; files recycled then still live there.
const LegacyRecycleBinDirectory = "quarantine"

// recycleDirectory is today's folder in rootPath's own recycle bin, made if needed.
func (q RecycleBin) recycleDirectory(rootPath string) (string, error) {
	day := q.clock.Now().UTC().Format("2006-01-02")
	dir := filepath.Join(rootPath, RecycleBinDirectory, day)
	if err := q.fsys.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("recycle bin: create %q: %w", dir, err)
	}
	return dir, nil
}

// maxRecycledBaseBytes keeps "<id>-<name>" inside the 255-byte component limit.
const maxRecycledBaseBytes = 120

// recycledBaseName is the file's name cut to fit, its extension kept.
func recycledBaseName(originalPath string) string {
	base := filepath.Base(originalPath)
	if len(base) <= maxRecycledBaseBytes {
		return base
	}
	extension := filepath.Ext(base)
	if len(extension) > 16 {
		extension = ""
	}
	return truncateUTF8(base[:len(base)-len(extension)], maxRecycledBaseBytes-len(extension)) + extension
}

func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func recycleBinEntryFromRow(row librarydb.RecycleBin) Entry {
	return Entry{
		ID: row.ID, OriginalPath: row.OriginalPath, RecycledPath: row.RecycledPath,
		RootFolderID: int64Ptr(row.RootFolderID), MediaObjectID: int64Ptr(row.MediaObjectID),
		AcquisitionID: int64Ptr(row.AcquisitionID), Reason: Reason(row.Reason),
		SizeBytes: row.SizeBytes, RecycledAt: row.RecycledAt, ExpiresAt: row.ExpiresAt,
		RestoredAt: int64Ptr(row.RestoredAt), ReplacedByObjectID: int64Ptr(row.ReplacedByMediaObjectID),
	}
}
