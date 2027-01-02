package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// quickHashSampleBytes is how much of a file's head and tail the quick hash reads --
// section 10.4's "stat verify" layer, cheap enough to run on every newly seen path,
// unlike the full-file content hash.
const quickHashSampleBytes = 65536

// QuickHash is media_object.quick_hash: size plus head and tail samples; cheap identity, not proof, so a collision only wastes a dedupe lookup (size is checked too).
func QuickHash(fsys fsx.FS, absolutePath string, size int64) (string, error) {
	file, err := fsys.Open(absolutePath)
	if err != nil {
		return "", fmt.Errorf("library: quick hash %s: %w", absolutePath, err)
	}
	defer func() { _ = file.Close() }()
	return quickHashOf(file, absolutePath, size)
}

// FileVanished reports a hashing failure caused by the file going away or shrinking between the probe and the read.
func FileVanished(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Hashes is QuickHash and, when withOSHash, OSHash from one open of the file.
func Hashes(fsys fsx.FS, absolutePath string, size int64, withOSHash bool) (quick, os string, err error) {
	file, err := fsys.Open(absolutePath)
	if err != nil {
		return "", "", fmt.Errorf("library: hash %s: %w", absolutePath, err)
	}
	defer func() { _ = file.Close() }()
	if quick, err = quickHashOf(file, absolutePath, size); err != nil {
		return "", "", err
	}
	if withOSHash {
		if os, err = osHashOf(file, absolutePath, size); err != nil {
			return "", "", err
		}
	}
	return quick, os, nil
}

func quickHashOf(file fsx.File, absolutePath string, size int64) (string, error) {
	hash := sha256.New()
	hash.Write(fmt.Appendf(nil, "%d:", size))

	head := make([]byte, min(int64(quickHashSampleBytes), size))
	if _, err := io.ReadFull(file, head); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("library: quick hash %s: %w", absolutePath, err)
	}
	hash.Write(head)

	if size > quickHashSampleBytes {
		tail := make([]byte, quickHashSampleBytes)
		if _, err := file.ReadAt(tail, size-quickHashSampleBytes); err != nil {
			return "", fmt.Errorf("library: quick hash %s: %w", absolutePath, err)
		}
		hash.Write(tail)
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

// PhysicalFile is one file a scan found, with its quick hash already computed --
// Register never reads bytes itself, since a file read cannot happen while holding
// the write transaction it runs in (Invariant 2).
type PhysicalFile struct {
	RelPath   string
	SizeBytes int64
	QuickHash string
	// OSHash is empty for anything but video.
	OSHash      string
	FirstSeenAt time.Time
	// Separate gives a new path its own object although the library holds these bytes already: a copy made of a
	// library file, which deleting or retagging must not take the original with it.
	Separate bool
}

// Physical records what a scan found: media_object and library_path (section 5.2).
// Deciding what a file *is* belongs to a media type's Identifier chain (ADR-24); this
// only records that the bytes exist.
type Physical struct{ store *store.Store }

// NewPhysical builds it over an open library store.
func NewPhysical(opened *store.Store) Physical { return Physical{store: opened} }

// RegisteredFile is one file RegisterBatch recorded: its media_object (possibly merged by ADR-11 dedupe) and the library_path this call touched; callers needing their own path need both, since paths are never shared.
type RegisteredFile struct {
	MediaObjectID int64
	LibraryPathID int64
	// ContentChanged is a known path whose bytes differ from what its object recorded: the object was updated in place,
	// or, when other paths share it, this path was moved to an object of its own.
	ContentChanged bool
	// Created is an object this call made; PathAdded a path this call made. A rollback removes exactly these.
	Created   bool
	PathAdded bool
}

// Unregister takes back what RegisterBatch just recorded for a placement that failed afterwards: the objects it created
// and the paths it added to objects that already existed. It never touches a row the call did not make.
func (p Physical) Unregister(ctx context.Context, files []RegisteredFile) error {
	if len(files) == 0 {
		return nil
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, file := range files {
			switch {
			case file.Created:
				if err := queries.DeleteMediaObject(ctx, file.MediaObjectID); err != nil {
					return err
				}
			case file.PathAdded:
				if err := queries.DeleteLibraryPath(ctx, file.LibraryPathID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: unregister placed files: %w", err)
	}
	return nil
}

// RegisterBatch finds or creates the media_object and library_path row for each file,
// in one transaction (Invariant 2) -- the same bound a scan batch already commits at.
// Results come back in the same order as files.
func (p Physical) RegisterBatch(ctx context.Context, rootFolderID int64, files []PhysicalFile) ([]RegisteredFile, error) {
	registered := make([]RegisteredFile, len(files))
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for index, file := range files {
			result, err := registerOne(ctx, queries, rootFolderID, file, p.store.Now())
			if err != nil {
				return fmt.Errorf("library: register %s: %w", file.RelPath, err)
			}
			registered[index] = result
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return registered, nil
}

func registerOne(
	ctx context.Context, queries *librarydb.Queries, rootFolderID int64, file PhysicalFile, now time.Time,
) (RegisteredFile, error) {
	existing, err := queries.GetPathByLocation(ctx, librarydb.GetPathByLocationParams{
		RootFolderID: rootFolderID, RelPath: file.RelPath,
	})
	if err == nil {
		// Re-observing a known path is what proves it is still present (section
		// 10.4), whether or not it was ever marked missing.
		if err := queries.TouchLibraryPath(ctx, librarydb.TouchLibraryPathParams{
			LastSeenAt: file.FirstSeenAt.Unix(), ID: existing.ID,
		}); err != nil {
			return RegisteredFile{}, fmt.Errorf("touch path: %w", err)
		}
		if existing.MissingSince.Valid {
			if err := recomputeWorksOfObjectTx(ctx, queries, existing.MediaObjectID, now); err != nil {
				return RegisteredFile{}, fmt.Errorf("file back: %w", err)
			}
		}
		return remeasured(ctx, queries, existing, file)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return RegisteredFile{}, fmt.Errorf("look up: %w", err)
	}

	mediaObjectID, created, err := findOrCreateObject(ctx, queries, file)
	if err != nil {
		return RegisteredFile{}, err
	}

	libraryPathID, err := queries.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
		MediaObjectID: mediaObjectID, RootFolderID: rootFolderID, RelPath: file.RelPath,
		LinkKind: "primary", IsPrimary: 1, CreatedAt: file.FirstSeenAt.Unix(),
		LastSeenAt: file.FirstSeenAt.Unix(),
	})
	if err != nil {
		return RegisteredFile{}, fmt.Errorf("add path: %w", err)
	}
	return RegisteredFile{MediaObjectID: mediaObjectID, LibraryPathID: libraryPathID, Created: created, PathAdded: true}, nil
}

// remeasured gives a re-observed path the size and hash it has now. An object that only this path holds is updated in
// place, keeping its links; one shared with other paths is no longer what this path holds, so the path moves to the
// object its bytes belong to and is identified afresh.
func remeasured(ctx context.Context, queries *librarydb.Queries, existing librarydb.LibraryPath, file PhysicalFile) (RegisteredFile, error) {
	unchanged := RegisteredFile{MediaObjectID: existing.MediaObjectID, LibraryPathID: existing.ID}
	if file.QuickHash == "" {
		return unchanged, nil
	}
	object, err := queries.GetMediaObject(ctx, existing.MediaObjectID)
	if err != nil {
		return RegisteredFile{}, fmt.Errorf("load object: %w", err)
	}
	if object.QuickHash == file.QuickHash && object.SizeBytes == file.SizeBytes {
		return unchanged, nil
	}
	paths, err := queries.ListPathsForObject(ctx, existing.MediaObjectID)
	if err != nil {
		return RegisteredFile{}, fmt.Errorf("list paths of object: %w", err)
	}
	if len(paths) <= 1 {
		if err := resetObjectContent(ctx, queries, librarydb.SetMediaObjectContentParams{
			SizeBytes: file.SizeBytes, QuickHash: file.QuickHash, Oshash: sql.NullString{String: file.OSHash, Valid: file.OSHash != ""},
			ID: existing.MediaObjectID,
		}); err != nil {
			return RegisteredFile{}, fmt.Errorf("update object content: %w", err)
		}
		unchanged.ContentChanged = true
		return unchanged, nil
	}
	detached, _, err := findOrCreateObject(ctx, queries, file)
	if err != nil {
		return RegisteredFile{}, err
	}
	if err := queries.SetLibraryPathObject(ctx, librarydb.SetLibraryPathObjectParams{MediaObjectID: detached, ID: existing.ID}); err != nil {
		return RegisteredFile{}, fmt.Errorf("move path to its own object: %w", err)
	}
	if err := queries.MoveTagWritesToObject(ctx, librarydb.MoveTagWritesToObjectParams{
		MediaObjectID: detached, PreviousObjectID: existing.MediaObjectID, RootFolderID: existing.RootFolderID, RelPath: existing.RelPath,
	}); err != nil {
		return RegisteredFile{}, fmt.Errorf("move its tag history: %w", err)
	}
	return RegisteredFile{MediaObjectID: detached, LibraryPathID: existing.ID, ContentChanged: true}, nil
}

// findOrCreateObject reuses an existing media_object sharing this quick hash and size
// -- a second path to bytes already known, such as a hardlink -- rather than creating
// a duplicate (ADR-11: "cross-entry: hardlink, else the user picks").
func findOrCreateObject(ctx context.Context, queries *librarydb.Queries, file PhysicalFile) (id int64, created bool, err error) {
	var matches []librarydb.MediaObject
	if !file.Separate {
		matches, err = queries.FindMediaObjectsByQuickHash(ctx, file.QuickHash)
	}
	if err != nil {
		return 0, false, fmt.Errorf("find by quick hash: %w", err)
	}
	for _, match := range matches {
		if match.SizeBytes == file.SizeBytes {
			return match.ID, false, nil
		}
	}

	createdID, err := queries.CreateMediaObject(ctx, librarydb.CreateMediaObjectParams{
		SizeBytes: file.SizeBytes, QuickHash: file.QuickHash, Oshash: sql.NullString{String: file.OSHash, Valid: file.OSHash != ""},
		FirstSeenAt: file.FirstSeenAt.Unix(), Kind: sql.NullString{String: string(filekind.Of(file.RelPath)), Valid: true},
	})
	if err != nil {
		return 0, false, fmt.Errorf("create media object: %w", err)
	}
	return createdID, true, nil
}

// classifyPage is how many media objects one transaction of ClassifyKinds sets (Invariant 2).
const classifyPage = 200

// ClassifyKinds gives every media object still without a kind the kind of its path, a page per transaction, and
// answers how many it set: the rows registered before media_object had a kind (revision 2, D3).
func (p Physical) ClassifyKinds(ctx context.Context) (int, error) {
	classified := 0
	var after int64
	for {
		rows, err := librarydb.New(p.store.Read()).ListUnclassifiedMediaObjects(ctx, librarydb.ListUnclassifiedMediaObjectsParams{
			AfterID: after, PageSize: classifyPage,
		})
		if err != nil || len(rows) == 0 {
			return classified, err
		}
		err = p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, row := range rows {
				if err := queries.SetMediaObjectKind(ctx, librarydb.SetMediaObjectKindParams{
					Kind: sql.NullString{String: string(filekind.Of(row.RelPath)), Valid: true}, ID: row.ID,
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return classified, fmt.Errorf("library: classify media objects: %w", err)
		}
		after, classified = rows[len(rows)-1].ID, classified+len(rows)
	}
}

// UnmeasuredFile is one media_object still waiting for ADR-39's measured half,
// with the primary path a probe needs to actually read it.
type UnmeasuredFile struct {
	MediaObjectID int64
	// SizeBytes is set by the probe lists only: a failure is remembered for the size it failed at.
	SizeBytes    int64
	RootFolderID int64
	RelPath      string
	// NeedsPhash is set by the video hash list only: the file has no phash attempt at its size yet.
	NeedsPhash bool
	// FirstSeenAt is set by the video hash list only: when the file was first found, so a new import is told from the backlog.
	FirstSeenAt int64
}

const unmeasuredChunk = 200

// UnmeasuredAt is the files at these places of a root that have no measured attributes yet; ebooks never get any.
func (p Physical) UnmeasuredAt(ctx context.Context, rootFolderID int64, relPaths []string) ([]UnmeasuredFile, error) {
	var files []UnmeasuredFile
	for chunk := range slices.Chunk(relPaths, unmeasuredChunk) {
		rows, err := librarydb.New(p.store.Read()).ListUnmeasuredAt(ctx, librarydb.ListUnmeasuredAtParams{RootFolderID: rootFolderID, RelPaths: chunk})
		if err != nil {
			return nil, fmt.Errorf("library: unmeasured files: %w", err)
		}
		for _, row := range rows {
			files = append(files, UnmeasuredFile{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, RelPath: row.RelPath})
		}
	}
	return files, nil
}

// ListUnmeasured pages media_object rows with no measured_attributes_id, oldest first, resumable by cursor (ADR-35) so a failing probe does not block later files.
func (p Physical) ListUnmeasured(ctx context.Context, afterID, pageSize, now int64) ([]UnmeasuredFile, error) {
	var files []UnmeasuredFile
	for int64(len(files)) < pageSize {
		rows, err := librarydb.New(p.store.Read()).ListUnmeasured(ctx, librarydb.ListUnmeasuredParams{
			AfterID: afterID, PageSize: pageSize, Now: now,
		})
		if err != nil {
			return nil, fmt.Errorf("library: list unmeasured: %w", err)
		}
		for _, row := range rows {
			afterID = row.ID
			// Books are excluded in SQL by kind; this guards an object whose kind was never set.
			if filekind.Of(row.RelPath) == filekind.Book {
				continue
			}
			files = append(files, UnmeasuredFile{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, RelPath: row.RelPath})
		}
		if int64(len(rows)) < pageSize {
			break
		}
	}
	return files, nil
}

// ListVideoWithoutOshash pages through the video files scanned before the hash was written at scan time, oldest id first.
func (p Physical) ListVideoWithoutOshash(ctx context.Context, afterID int64, pageSize int64) ([]UnmeasuredFile, error) {
	rows, err := librarydb.New(p.store.Read()).ListVideoWithoutOshash(ctx, librarydb.ListVideoWithoutOshashParams{AfterID: afterID, PageSize: pageSize})
	if err != nil {
		return nil, fmt.Errorf("library: list video without oshash: %w", err)
	}
	files := make([]UnmeasuredFile, len(rows))
	for index, row := range rows {
		files[index] = UnmeasuredFile{MediaObjectID: row.ID, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return files, nil
}

// ListAudioWithoutFingerprint pages through the audio files whose raw fingerprint was never taken, oldest id first.
func (p Physical) ListAudioWithoutFingerprint(ctx context.Context, afterID int64, pageSize int64) ([]UnmeasuredFile, error) {
	rows, err := librarydb.New(p.store.Read()).ListAudioWithoutFingerprint(ctx, librarydb.ListAudioWithoutFingerprintParams{AfterID: afterID, PageSize: pageSize})
	if err != nil {
		return nil, fmt.Errorf("library: list audio without fingerprint: %w", err)
	}
	files := make([]UnmeasuredFile, len(rows))
	for index, row := range rows {
		files[index] = UnmeasuredFile{MediaObjectID: row.ID, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return files, nil
}

// SetAudioFingerprint records a file's raw Chromaprint values (none, for a file fpcalc could not read, so it is not asked
// again until its bytes change).
func (p Physical) SetAudioFingerprint(ctx context.Context, mediaObjectID int64, values []uint32) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.SetAudioFingerprint(ctx, librarydb.SetAudioFingerprintParams{MediaObjectID: mediaObjectID, AudioFp: EncodeFingerprint(values)}); err != nil {
			return err
		}
		return queries.SetAudioFingerprintPrefix(ctx, librarydb.SetAudioFingerprintPrefixParams{
			AudioFpPrefix: sql.NullInt64{Int64: int64(prefixOf(values)), Valid: len(values) > 0}, ID: mediaObjectID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: set audio fingerprint %d: %w", mediaObjectID, err)
	}
	return nil
}

// SetOshash records the hash of a file scanned before it was computed.
func (p Physical) SetOshash(ctx context.Context, mediaObjectID int64, oshash string) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetOshash(ctx, librarydb.SetOshashParams{Oshash: sql.NullString{String: oshash, Valid: oshash != ""}, ID: mediaObjectID})
	})
	if err != nil {
		return fmt.Errorf("library: set oshash %d: %w", mediaObjectID, err)
	}
	return nil
}

// CountProbeWork is how many files a probe sweep has to read now: unmeasured, measured before the probe read more,
// video without an oshash, and (when pictures are made) video without a hash or preview.
func (p Physical) CountProbeWork(ctx context.Context, hashPictures, previews bool, now int64) (int64, error) {
	queries := librarydb.New(p.store.Read())
	var total int64
	for _, count := range []func() (int64, error){
		func() (int64, error) { return queries.CountUnmeasured(ctx, now) },
		func() (int64, error) {
			return queries.CountStaleProbes(ctx, librarydb.CountStaleProbesParams{BelowVersion: ProbeVersionLyrics, LanguagesVersion: ProbeVersionLanguages, Now: now})
		},
		func() (int64, error) {
			return queries.CountStaleVideoProbes(ctx, librarydb.CountStaleVideoProbesParams{BelowVersion: ProbeVersionVideo, Now: now})
		},
		func() (int64, error) { return queries.CountVideoWithoutOshash(ctx) },
	} {
		n, err := count()
		if err != nil {
			return 0, fmt.Errorf("library: count probe work: %w", err)
		}
		total += n
	}
	if hashPictures {
		n, err := p.CountVideoWithoutHashOrPreview(ctx, previews)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// CountVideoWithoutHashOrPreview counts the videos ListVideoWithoutHashOrPreview would page through, for a sweep's progress.
func (p Physical) CountVideoWithoutHashOrPreview(ctx context.Context, wantPreviews bool) (int64, error) {
	want := boolToInt(wantPreviews)
	total, err := librarydb.New(p.store.Read()).CountVideoWithoutHashOrPreview(ctx, librarydb.CountVideoWithoutHashOrPreviewParams{Version: PreviewVersion, WantPreviews: want})
	if err != nil {
		return 0, fmt.Errorf("library: count video without hash or preview: %w", err)
	}
	return total, nil
}

// ListVideoWithoutHashOrPreview pages through the video files with no phash attempt at their size yet, oldest id first,
// and with wantPreviews the videos with no preview pictures yet too.
func (p Physical) ListVideoWithoutHashOrPreview(ctx context.Context, afterID int64, pageSize int64, wantPreviews bool) ([]UnmeasuredFile, error) {
	want := boolToInt(wantPreviews)
	rows, err := librarydb.New(p.store.Read()).ListVideoWithoutHashOrPreview(ctx, librarydb.ListVideoWithoutHashOrPreviewParams{
		AfterID: afterID, Version: PreviewVersion, WantPreviews: want, PageSize: pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list video without hash or preview: %w", err)
	}
	files := make([]UnmeasuredFile, len(rows))
	for index, row := range rows {
		files[index] = UnmeasuredFile{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, RelPath: row.RelPath, NeedsPhash: row.NeedsPhash == 1, FirstSeenAt: row.FirstSeenAt}
	}
	return files, nil
}

// SetVideoPreview records that a video's preview pictures are on disk, and which of them.
func (p Physical) SetVideoPreview(ctx context.Context, mediaObjectID int64, hasFrame, hasSheet bool, madeAt int64) error {
	flag := func(on bool) int64 {
		if on {
			return 1
		}
		return 0
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetVideoPreview(ctx, librarydb.SetVideoPreviewParams{
			MediaObjectID: mediaObjectID, AlgorithmVersion: PreviewVersion, HasFrame: flag(hasFrame), HasSheet: flag(hasSheet), MadeAt: madeAt,
		})
	})
	if err != nil {
		return fmt.Errorf("library: set video preview %d: %w", mediaObjectID, err)
	}
	return nil
}

// The probe versions: what a probe read of a file, kept beside it in media_probe so a stale one is found by number.
const (
	// ProbeVersionLyrics read the lyrics language too.
	ProbeVersionLyrics = 2
	// ProbeVersionVideo read a video's picture, subtitle tracks (with their forced and hearing-impaired marks) and encoder's CRF too.
	ProbeVersionVideo = 4
	// ProbeVersionLanguages states every language the interface offers in two letters; what the probe reads now.
	ProbeVersionLanguages = 5
	ProbeVersionCurrent   = ProbeVersionLanguages
)

// ListStaleProbes pages through the files probed before the probe read lyrics languages, or whose kept languages it now spells differently, oldest id first.
func (p Physical) ListStaleProbes(ctx context.Context, afterID, pageSize, now int64) ([]UnmeasuredFile, error) {
	rows, err := librarydb.New(p.store.Read()).ListStaleProbes(ctx, librarydb.ListStaleProbesParams{
		BelowVersion: ProbeVersionLyrics, LanguagesVersion: ProbeVersionLanguages, AfterID: afterID, PageSize: pageSize, Now: now,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list stale probes: %w", err)
	}
	files := make([]UnmeasuredFile, len(rows))
	for index, row := range rows {
		files[index] = UnmeasuredFile{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return files, nil
}

// ListStaleVideoProbes pages through the video files probed before the probe read the picture and subtitle tracks.
func (p Physical) ListStaleVideoProbes(ctx context.Context, afterID, pageSize, now int64) ([]UnmeasuredFile, error) {
	rows, err := librarydb.New(p.store.Read()).ListStaleVideoProbes(ctx, librarydb.ListStaleVideoProbesParams{
		BelowVersion: ProbeVersionVideo, AfterID: afterID, PageSize: pageSize, Now: now,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list stale video probes: %w", err)
	}
	files := make([]UnmeasuredFile, len(rows))
	for index, row := range rows {
		files[index] = UnmeasuredFile{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return files, nil
}

// FileOnRoot is one real file currently on a root, for ADR-51's drain --
// the primary path only (see ListPathsForRootWithSize's own doc comment for
// the narrow cross-entry-hardlink gap this leaves).
type FileOnRoot struct {
	MediaObjectID int64
	RelPath       string
	SizeBytes     int64
}

// drainPageSize mirrors the other cursor-paginated readers in this file
// (ADR-22): bounded per page, regardless of how many pages PathsForRoot
// itself walks through in one call.
const drainPageSize = 1000

// PathsForRoot returns every file on a root with sizes for ADR-51's drain, paging internally to keep each query bounded (ADR-22).
func (p Physical) PathsForRoot(ctx context.Context, rootFolderID int64) ([]FileOnRoot, error) {
	var files []FileOnRoot
	seen := map[int64]bool{}
	afterID := int64(0)
	for {
		rows, err := librarydb.New(p.store.Read()).ListPathsForRootWithSize(ctx, librarydb.ListPathsForRootWithSizeParams{
			RootFolderID: rootFolderID, AfterID: afterID, PageSize: drainPageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("library: paths for root %d: %w", rootFolderID, err)
		}
		for _, row := range rows {
			// By path: one object may have several primary paths here, so its id is no cursor.
			afterID = row.ID
			// One entry per object, as a move job holds one item per object.
			if seen[row.MediaObjectID] {
				continue
			}
			seen[row.MediaObjectID] = true
			files = append(files, FileOnRoot{
				MediaObjectID: row.MediaObjectID, RelPath: row.RelPath, SizeBytes: row.SizeBytes,
			})
		}
		if int64(len(rows)) < drainPageSize {
			return files, nil
		}
	}
}

// PathsForWorkOnRoot returns one work's files on a root folder, size included: a rename of that work alone.
func (p Physical) PathsForWorkOnRoot(ctx context.Context, rootFolderID, workID int64) ([]FileOnRoot, error) {
	rows, err := librarydb.New(p.store.Read()).ListWorkPathsOnRoot(ctx, librarydb.ListWorkPathsOnRootParams{
		WorkID: workID, RootFolderID: rootFolderID,
	})
	if err != nil {
		return nil, fmt.Errorf("library: paths of work %d on root %d: %w", workID, rootFolderID, err)
	}
	files := make([]FileOnRoot, len(rows))
	for i, row := range rows {
		files[i] = FileOnRoot{MediaObjectID: row.MediaObjectID, RelPath: row.RelPath, SizeBytes: row.SizeBytes}
	}
	return files, nil
}

// Exists reports whether a media_object id is real, for the API layer before actions like RemoveAndBlock that do not fail on unknown ids.
func (p Physical) Exists(ctx context.Context, mediaObjectID int64) (bool, error) {
	_, err := librarydb.New(p.store.Read()).GetMediaObject(ctx, mediaObjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("library: check object %d exists: %w", mediaObjectID, err)
	}
	return true, nil
}

// ObjectSize answers a media_object's size in bytes.
func (p Physical) ObjectSize(ctx context.Context, mediaObjectID int64) (int64, error) {
	object, err := librarydb.New(p.store.Read()).GetMediaObject(ctx, mediaObjectID)
	if err != nil {
		return 0, fmt.Errorf("library: size of object %d: %w", mediaObjectID, err)
	}
	return object.SizeBytes, nil
}

// ObjectBytes answers the size and quick hash a media_object was registered with, what tells a copy of its bytes.
func (p Physical) ObjectBytes(ctx context.Context, mediaObjectID int64) (int64, string, error) {
	object, err := librarydb.New(p.store.Read()).GetMediaObject(ctx, mediaObjectID)
	if err != nil {
		return 0, "", fmt.Errorf("library: bytes of object %d: %w", mediaObjectID, err)
	}
	return object.SizeBytes, object.QuickHash, nil
}

// PathRow is one recorded path of a media object, for the callers that may not name the generated type.
type PathRow = librarydb.LibraryPath

// PathsForObject answers every library_path of an object, primary first, since ADR-11 hardlinking gives one set of bytes several paths and removal (ADR-53) must reach all.
func (p Physical) PathsForObject(ctx context.Context, mediaObjectID int64) ([]librarydb.LibraryPath, error) {
	rows, err := librarydb.New(p.store.Read()).ListPathsForObject(ctx, mediaObjectID)
	if err != nil {
		return nil, fmt.Errorf("library: paths for object %d: %w", mediaObjectID, err)
	}
	return rows, nil
}

// WorksOfFile lists the works a file is linked to.
func (p Physical) WorksOfFile(ctx context.Context, mediaObjectID int64) ([]int64, error) {
	ids, err := librarydb.New(p.store.Read()).ListWorksOfFile(ctx, mediaObjectID)
	if err != nil {
		return nil, fmt.Errorf("library: works of file %d: %w", mediaObjectID, err)
	}
	return ids, nil
}

// HoldsFiles says the library still has a file on the root that is not missing.
func (p Physical) HoldsFiles(ctx context.Context, rootFolderID int64) (bool, error) {
	holds, err := librarydb.New(p.store.Read()).RootHoldsFiles(ctx, rootFolderID)
	if err != nil {
		return false, fmt.Errorf("library: files on root %d: %w", rootFolderID, err)
	}
	return holds == 1, nil
}

// LibraryBytes is what the library holds on the root: each file once, at its primary path.
func (p Physical) LibraryBytes(ctx context.Context, rootFolderID int64) (int64, error) {
	bytes, err := librarydb.New(p.store.Read()).RootLibraryBytes(ctx, rootFolderID)
	if err != nil {
		return 0, fmt.Errorf("library: bytes on root %d: %w", rootFolderID, err)
	}
	return bytes, nil
}

// ErrPathNotFound means the (rootFolderID, relPath) pair Relocate was asked
// to move no longer names a library_path row -- a concurrent change since
// Plan ran (a rescan, another move, a manual edit), not a bug in the caller.
var ErrPathNotFound = errors.New("library: no library_path at the given location")

// ErrDestinationOccupied means another library_path already holds the destination: retrying cannot succeed.
var ErrDestinationOccupied = errors.New("library: another file already holds the destination path")

// Extended result codes of SQLITE_CONSTRAINT_PRIMARYKEY and SQLITE_CONSTRAINT_UNIQUE.
const (
	sqliteConstraintPrimaryKey = 1555
	sqliteConstraintUnique     = 2067
)

// sqliteUniqueViolation is a uniqueness conflict, which a retry cannot resolve (a trigger's abort, or a busy store, can).
func sqliteUniqueViolation(err error) bool {
	var coded interface{ Code() int }
	return errors.As(err, &coded) && (coded.Code() == sqliteConstraintUnique || coded.Code() == sqliteConstraintPrimaryKey)
}

// Relocate is ADR-51's RECORD step: media_object never changes (Invariant 70), only its location, matched by the old (root_folder_id, rel_path) a PlannedMove carries.
func (p Physical) Relocate(ctx context.Context, oldRootFolderID int64, oldRelPath string, newRootFolderID int64, newRelPath string) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		if err := librarydb.New(tx).DeleteStaleDestinationPath(ctx, librarydb.DeleteStaleDestinationPathParams{
			NewRootFolderID: newRootFolderID, NewRelPath: newRelPath,
			OldRootFolderID: oldRootFolderID, OldRelPath: oldRelPath,
		}); err != nil {
			return err
		}
		affected, err := librarydb.New(tx).RelocateLibraryPath(ctx, librarydb.RelocateLibraryPathParams{
			NewRootFolderID: newRootFolderID, NewRelPath: newRelPath,
			OldRootFolderID: oldRootFolderID, OldRelPath: oldRelPath,
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrPathNotFound
		}
		// A queued file is listed where it now is.
		if err := librarydb.New(tx).MoveUnidentifiedWithPath(ctx, librarydb.MoveUnidentifiedWithPathParams{
			RootFolderID: newRootFolderID, RelPath: newRelPath,
		}); err != nil {
			return err
		}
		if oldRootFolderID == newRootFolderID {
			return nil
		}
		// A move between roots takes the works' presence with it, so the library they left stops listing them.
		if err := librarydb.New(tx).LinkWorksOfPathToRoot(ctx, librarydb.LinkWorksOfPathToRootParams{
			RootFolderID: newRootFolderID, RelPath: newRelPath,
		}); err != nil {
			return err
		}
		return librarydb.New(tx).UnlinkWorksOfPathFromRoot(ctx, librarydb.UnlinkWorksOfPathFromRootParams{
			OldRootFolderID: oldRootFolderID, NewRootFolderID: newRootFolderID, NewRelPath: newRelPath,
		})
	})
	if sqliteUniqueViolation(err) {
		err = fmt.Errorf("%w: %w", ErrDestinationOccupied, err)
	}
	if err != nil {
		return fmt.Errorf("library: relocate %d:%s to %d:%s: %w",
			oldRootFolderID, oldRelPath, newRootFolderID, newRelPath, err)
	}
	return nil
}

// DeleteObject removes a media_object, cascading to its paths and coverage and recounting every work it counted for, for callers certain the bytes are gone; MarkMissing covers a scan's uncertainty (section 10.4).
func (p Physical) DeleteObject(ctx context.Context, mediaObjectID int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		works, err := queries.ListWorkIDsOfObject(ctx, mediaObjectID)
		if err != nil {
			return err
		}
		if err := queries.DeleteMediaObject(ctx, mediaObjectID); err != nil {
			return err
		}
		for _, workID := range works {
			if err := recomputeWorkItemsTx(ctx, queries, workID, p.store.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: delete object %d: %w", mediaObjectID, err)
	}
	return nil
}

// ExistingObjectIDs answers which of the media objects still exist, asked in chunks of 200.
func (p Physical) ExistingObjectIDs(ctx context.Context, ids []int64) (map[int64]bool, error) {
	found := make(map[int64]bool, len(ids))
	for start := 0; start < len(ids); start += 200 {
		if err := p.existingChunk(ctx, ids[start:min(start+200, len(ids))], found); err != nil {
			return nil, fmt.Errorf("library: look up media objects: %w", err)
		}
	}
	return found, nil
}

func (p Physical) existingChunk(ctx context.Context, chunk []int64, found map[int64]bool) error {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
	arguments := make([]any, len(chunk))
	for index, id := range chunk {
		arguments[index] = id
	}
	rows, err := p.store.Read().QueryContext(ctx, `SELECT id FROM media_object WHERE id IN (`+placeholders+`)`, arguments...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		found[id] = true
	}
	return rows.Err()
}

// DeleteLibraryPathRow removes one library_path row and leaves the object and other paths, for removing only one's own copy of shared bytes (4.22; ImportRevert.recycleObject).
func (p Physical) DeleteLibraryPathRow(ctx context.Context, libraryPathID int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteLibraryPath(ctx, libraryPathID)
	})
	if err != nil {
		return fmt.Errorf("library: delete path %d: %w", libraryPathID, err)
	}
	return nil
}

// ClaimedAttributesFor answers the claimed half of ADR-39 for one file, when
// there is one -- found is false for a file whose release name RecordClaimedFiles
// (todo 4.2) has not been run against yet, or one that predates it.
func (p Physical) ClaimedAttributesFor(ctx context.Context, mediaObjectID int64) (AttributeClaim, bool, error) {
	queries := librarydb.New(p.store.Read())
	object, err := queries.GetMediaObject(ctx, mediaObjectID)
	if err != nil {
		return AttributeClaim{}, false, fmt.Errorf("library: get media object: %w", err)
	}
	if !object.ClaimedAttributesID.Valid {
		return AttributeClaim{}, false, nil
	}
	row, err := queries.GetAttributes(ctx, object.ClaimedAttributesID.Int64)
	if err != nil {
		return AttributeClaim{}, false, fmt.Errorf("library: get claimed attributes: %w", err)
	}
	return attributeClaimFromRow(row), true, nil
}

// MeasuredScalars are per-file facts stored on media_object, not interned, since they are unique per file.
type MeasuredScalars struct {
	DurationMs                                 int64
	Width, Height                              int
	VideoBitrate, AudioBitrate, OverallBitrate int64
	// ProbeVersion is what the probe read of the file, kept in media_probe so an older probe can be redone.
	ProbeVersion int64
}

// RecordMeasured writes ADR-39's measured half: intern into media_attributes and point media_object at it in one transaction; mismatchJSON is empty without a claimed side.
func (p Physical) RecordMeasured(
	ctx context.Context, mediaObjectID int64, claim AttributeClaim, scalars MeasuredScalars,
	mismatchJSON string, verifiedAt int64,
) error {
	return p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		attrRow, err := queries.InternAttributes(ctx, internParams(claim))
		if err != nil {
			return fmt.Errorf("intern measured attributes: %w", err)
		}
		if err := queries.DeleteProbeFailure(ctx, mediaObjectID); err != nil {
			return fmt.Errorf("forget probe failure: %w", err)
		}
		if err := queries.SetMediaProbe(ctx, librarydb.SetMediaProbeParams{
			MediaObjectID: mediaObjectID, ProbeVersion: scalars.ProbeVersion, ProbedAt: verifiedAt,
		}); err != nil {
			return fmt.Errorf("record probe: %w", err)
		}
		return queries.SetMeasuredAttributes(ctx, librarydb.SetMeasuredAttributesParams{
			MeasuredAttributesID:  sql.NullInt64{Int64: attrRow.ID, Valid: true},
			AttributeMismatchJson: nullString(mismatchJSON),
			DurationMs:            sql.NullInt64{Int64: scalars.DurationMs, Valid: scalars.DurationMs > 0},
			Width:                 sql.NullInt64{Int64: int64(scalars.Width), Valid: scalars.Width > 0},
			Height:                sql.NullInt64{Int64: int64(scalars.Height), Valid: scalars.Height > 0},
			VideoBitrate:          sql.NullInt64{Int64: scalars.VideoBitrate, Valid: scalars.VideoBitrate > 0},
			AudioBitrate:          sql.NullInt64{Int64: scalars.AudioBitrate, Valid: scalars.AudioBitrate > 0},
			OverallBitrate:        sql.NullInt64{Int64: scalars.OverallBitrate, Valid: scalars.OverallBitrate > 0},
			VerifiedAt:            sql.NullInt64{Int64: verifiedAt, Valid: true},
			ID:                    mediaObjectID,
		})
	})
}

// ClaimedFile is a file and what its release name claims of it.
type ClaimedFile struct {
	MediaObjectID int64
	Claim         AttributeClaim
}

// claimedChunk bounds the files one write records the claims of.
const claimedChunk = 200

// RecordClaimedFiles writes ADR-39's claimed half (todo 4.2) by the measured half's intern-then-point shape, with no
// scalars or mismatch since those need a measured side; one write per chunk of files.
func (p Physical) RecordClaimedFiles(ctx context.Context, files []ClaimedFile) error {
	for start := 0; start < len(files); start += claimedChunk {
		chunk := files[start:min(start+claimedChunk, len(files))]
		err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, file := range chunk {
				attrRow, err := queries.InternAttributes(ctx, internParams(file.Claim))
				if err != nil {
					return fmt.Errorf("intern claimed attributes: %w", err)
				}
				if err := queries.SetClaimedAttributes(ctx, librarydb.SetClaimedAttributesParams{
					ClaimedAttributesID: sql.NullInt64{Int64: attrRow.ID, Valid: true}, ID: file.MediaObjectID,
				}); err != nil {
					return fmt.Errorf("claimed attributes of %d: %w", file.MediaObjectID, err)
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: record claimed attributes: %w", err)
		}
	}
	return nil
}

// MarkMissing marks library_path rows in a root not observed since before as missing (section 10.4); only a completed full sweep's start time is valid, as incremental sweeps skip directories.
func (p Physical) MarkMissing(ctx context.Context, rootFolderID int64, before time.Time) (int, error) {
	beforeUnix := before.Unix()
	if err := p.noteMissingRecount(ctx, rootFolderID, beforeUnix); err != nil {
		return 0, err
	}
	total := 0
	for {
		var changed int64
		err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			var batchErr error
			changed, batchErr = librarydb.New(tx).MarkLibraryPathsMissing(ctx, librarydb.MarkLibraryPathsMissingParams{
				MissingSince: sql.NullInt64{Int64: beforeUnix, Valid: true},
				RootFolderID: rootFolderID, LastSeenAt: beforeUnix, Limit: dirtyBatchSize,
			})
			return batchErr
		})
		if err != nil {
			return total, fmt.Errorf("library: mark missing: %w", err)
		}
		// Each batch narrows what the next one matches, so a batch that changes
		// nothing means nothing is left to mark.
		if changed == 0 {
			break
		}
		total += int(changed)
	}
	return total, p.recountMissing(ctx, rootFolderID, beforeUnix)
}

// Vanishing answers how many of a root's paths a full sweep that started at before would mark missing, and how many
// paths the root holds: the mass-vanish guard's two numbers.
func (p Physical) Vanishing(ctx context.Context, rootFolderID int64, before time.Time) (vanishing, total int64, err error) {
	row, err := librarydb.New(p.store.Read()).CountVanishingPaths(ctx, librarydb.CountVanishingPathsParams{
		Before: before.Unix(), RootFolderID: rootFolderID,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("library: count vanishing paths of root %d: %w", rootFolderID, err)
	}
	return row.Vanishing, row.Total, nil
}

// VanishingPaths lists, relative to the root, what a full sweep that started at before would mark missing.
func (p Physical) VanishingPaths(ctx context.Context, rootFolderID int64, before time.Time) ([]string, error) {
	paths, err := librarydb.New(p.store.Read()).ListVanishingPaths(ctx, librarydb.ListVanishingPathsParams{
		RootFolderID: rootFolderID, Before: before.Unix(),
	})
	if err != nil {
		return nil, fmt.Errorf("library: vanishing paths of root %d: %w", rootFolderID, err)
	}
	return paths, nil
}

// noteMissingRecount records that a marking is under way, before its first path is marked, so a stop leaves the recount
// to FinishPendingRecounts.
func (p Physical) noteMissingRecount(ctx context.Context, rootFolderID, missingSince int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).NoteMissingRecount(ctx, librarydb.NoteMissingRecountParams{
			RootFolderID: rootFolderID, MissingSince: missingSince,
		})
	})
	if err != nil {
		return fmt.Errorf("library: note missing recount: %w", err)
	}
	return nil
}

// recountMissing recounts the works of one marking and forgets the marking once every work is done.
func (p Physical) recountMissing(ctx context.Context, rootFolderID, missingSince int64) error {
	if err := p.recomputeWorksMissingSince(ctx, rootFolderID, missingSince); err != nil {
		return err
	}
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeleteMissingRecount(ctx, librarydb.DeleteMissingRecountParams{
			RootFolderID: rootFolderID, MissingSince: missingSince,
		})
	})
	if err != nil {
		return fmt.Errorf("library: forget missing recount: %w", err)
	}
	return nil
}

// RecordNameReleases notes, for each file of a root with no release record, what its own name says; contents are not read.
func (p Physical) RecordNameReleases(ctx context.Context, rootFolderID int64, read func(relPath string) (NameRelease, bool)) (int, error) {
	const page = 200
	var after int64
	recorded := 0
	for {
		rows, err := librarydb.New(p.store.Read()).ListFilesWithoutRelease(ctx, librarydb.ListFilesWithoutReleaseParams{RootFolderID: rootFolderID, AfterID: after, PageSize: page})
		if err != nil {
			return recorded, fmt.Errorf("library: files without a release: %w", err)
		}
		var found []librarydb.AddNameReleaseParams
		for _, row := range rows {
			after = row.MediaObjectID
			if release, ok := read(row.RelPath); ok {
				found = append(found, librarydb.AddNameReleaseParams{
					MediaObjectID: row.MediaObjectID, ReleaseTitle: release.Title, Source: release.Source, ReleaseGroup: release.Group,
					Revision: int64(max(release.Revision, 1)),
				})
			}
		}
		if len(found) > 0 {
			err = p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
				queries := librarydb.New(tx)
				for _, one := range found {
					if err := queries.AddNameRelease(ctx, one); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return recorded, fmt.Errorf("library: releases read from names: %w", err)
			}
			recorded += len(found)
		}
		if len(rows) < page {
			return recorded, nil
		}
	}
}

// NameRelease is what a library file's own name says of the release it came in.
type NameRelease struct {
	Title, Source, Group string
	Revision             int
}

// FinishPendingRecounts recounts the works of every marking a stop interrupted; a second call finds nothing to do.
func (p Physical) FinishPendingRecounts(ctx context.Context) error {
	pending, err := librarydb.New(p.store.Read()).ListMissingRecounts(ctx)
	if err != nil {
		return fmt.Errorf("library: pending missing recounts: %w", err)
	}
	var first error
	for _, marking := range pending {
		if err := p.recountMissing(ctx, marking.RootFolderID, marking.MissingSince); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// recomputeWorksMissingSince brings the counts of every work that lost a file in one marking in line with it; one work
// failing does not stop the others, and the first error is returned after the last.
func (p Physical) recomputeWorksMissingSince(ctx context.Context, rootFolderID, missingSince int64) error {
	var first error
	var afterID int64
	for {
		works, err := librarydb.New(p.store.Read()).ListWorksWithPathsMissingSince(ctx, librarydb.ListWorksWithPathsMissingSinceParams{
			RootFolderID: rootFolderID, MissingSince: sql.NullInt64{Int64: missingSince, Valid: true},
			AfterID: afterID, PageSize: dirtyBatchSize,
		})
		if err != nil {
			return fmt.Errorf("library: works losing files: %w", err)
		}
		for _, workID := range works {
			if err := p.RecomputeWorkItems(ctx, workID); err != nil && first == nil {
				first = err
			}
		}
		if len(works) < dirtyBatchSize {
			return first
		}
		afterID = works[len(works)-1]
	}
}

// RecomputeWorkItems brings every desired item of a work back in line with the files that cover it, after files were
// removed (an import reverted): the counts are derived, and a deleted media_object takes its coverage rows with it.
func (p Physical) RecomputeWorkItems(ctx context.Context, workID int64) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return recomputeWorkItemsTx(ctx, librarydb.New(tx), workID, p.store.Now())
	})
	if err != nil {
		return fmt.Errorf("library: recompute items of work %d: %w", workID, err)
	}
	return nil
}

func recomputeWorkItemsTx(ctx context.Context, queries *librarydb.Queries, workID int64, now time.Time) error {
	items, err := queries.ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return err
	}
	listed := &workParts{}
	for _, item := range items {
		if item.SatisfactionKind == "SET" {
			if err := recomputeItemTx(ctx, queries, listed, item.ID, workID, now); err != nil {
				return err
			}
			continue
		}
		if err := queries.RecomputePresentCount(ctx, item.ID); err != nil {
			return err
		}
		fresh, err := queries.GetDesiredItem(ctx, item.ID)
		if err != nil {
			return err
		}
		if err := queries.SetDesiredItemState(ctx, librarydb.SetDesiredItemStateParams{
			State: recountedState(fresh.State, fresh.RequiredCount, fresh.PresentCount), PresentCount: fresh.PresentCount, ID: item.ID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// recomputeWorksOfObjectTx re-counts every work holding a file that just came back.
func recomputeWorksOfObjectTx(ctx context.Context, queries *librarydb.Queries, mediaObjectID int64, now time.Time) error {
	works, err := queries.ListWorkIDsOfObject(ctx, mediaObjectID)
	if err != nil {
		return err
	}
	for _, workID := range works {
		if err := recomputeWorkItemsTx(ctx, queries, workID, now); err != nil {
			return err
		}
	}
	return nil
}

// MergeObjectInto makes the dropped media object's paths further paths of the kept one, each recorded with the way
// it now shares bytes (linkKinds, by path id), and moves what the dropped one covered over to the kept one. Whatever
// the dropped object still had is removed with it: this is for a caller that has already linked every path it wants.
func (p Physical) MergeObjectInto(ctx context.Context, keepID, dropID int64, linkKinds map[int64]string) ([]int64, error) {
	var works []int64
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for pathID, kind := range linkKinds {
			if _, err := tx.ExecContext(ctx,
				`UPDATE library_path SET media_object_id = ?, link_kind = ?, is_primary = 0 WHERE id = ? AND media_object_id = ?`,
				keepID, kind, pathID, dropID); err != nil {
				return err
			}
		}
		var err error
		if works, err = workIDsOfObject(ctx, tx, dropID); err != nil {
			return err
		}
		for _, statement := range []string{
			`UPDATE OR IGNORE desired_item_file SET media_object_id = ? WHERE media_object_id = ?`,
			`UPDATE OR IGNORE work_file SET media_object_id = ? WHERE media_object_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, statement, keepID, dropID); err != nil {
				return err
			}
		}
		return librarydb.New(tx).DeleteMediaObject(ctx, dropID)
	})
	if err != nil {
		return nil, fmt.Errorf("library: merge object %d into %d: %w", dropID, keepID, err)
	}
	return works, nil
}

func workIDsOfObject(ctx context.Context, tx *sql.Tx, mediaObjectID int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT work_id FROM work_file WHERE media_object_id = ?`, mediaObjectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var works []int64
	for rows.Next() {
		var workID int64
		if err := rows.Scan(&workID); err != nil {
			return nil, err
		}
		works = append(works, workID)
	}
	return works, rows.Err()
}

// PlaybackFacts is what the built-in player needs of a file beyond where it is.
type PlaybackFacts struct {
	// Kind is media_object.kind: "audio", "video" or another file type, empty when never classified.
	Kind                              string
	DurationMs                        int64
	Container, VideoCodec, AudioCodec string
	Width, Height                     int
	// Bitrates are bit/s as the probe read them; 0 when unmeasured.
	OverallBitrate, VideoBitrate int64
	// SizeBytes and QuickHash identify the content.
	SizeBytes int64
	QuickHash string
}

// PlaybackFacts reads a file's kind, length and measured codecs; sql.ErrNoRows when there is no such object.
func (p Physical) PlaybackFacts(ctx context.Context, mediaObjectID int64) (PlaybackFacts, error) {
	queries := librarydb.New(p.store.Read())
	object, err := queries.GetMediaObject(ctx, mediaObjectID)
	if err != nil {
		return PlaybackFacts{}, fmt.Errorf("library: playback facts of object %d: %w", mediaObjectID, err)
	}
	facts := PlaybackFacts{
		Kind: object.Kind.String, DurationMs: object.DurationMs.Int64, Width: int(object.Width.Int64), Height: int(object.Height.Int64),
		OverallBitrate: object.OverallBitrate.Int64, VideoBitrate: object.VideoBitrate.Int64,
		SizeBytes: object.SizeBytes, QuickHash: object.QuickHash,
	}
	if !object.MeasuredAttributesID.Valid {
		return facts, nil
	}
	row, err := queries.GetAttributes(ctx, object.MeasuredAttributesID.Int64)
	if err != nil {
		return PlaybackFacts{}, fmt.Errorf("library: playback attributes of object %d: %w", mediaObjectID, err)
	}
	facts.Container, facts.VideoCodec, facts.AudioCodec = row.Container.String, row.VideoCodec.String, row.AudioCodec.String
	return facts, nil
}

// resetObjectContent gives an object new bytes and drops what was derived from the old ones, its fingerprint included.
func resetObjectContent(ctx context.Context, queries *librarydb.Queries, content librarydb.SetMediaObjectContentParams) error {
	if err := queries.SetMediaObjectContent(ctx, content); err != nil {
		return err
	}
	// What the old bytes' tags said is read again by the next check.
	if err := queries.DeleteTagFacts(ctx, content.ID); err != nil {
		return err
	}
	return queries.DeleteAudioFingerprint(ctx, content.ID)
}
