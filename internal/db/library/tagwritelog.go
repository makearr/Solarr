package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// TagRunKind says what made a run of tag writes.
type TagRunKind string

// The kinds of run.
const (
	TagRunWrite TagRunKind = "write"
	TagRunRetag TagRunKind = "retag"
	TagRunFix   TagRunKind = "fix"
)

// TagFieldCover is the log's field name for an embedded picture; its After is the picture's SHA-256.
const TagFieldCover = "cover"

// TaggedFile is the file a tag write touched.
type TaggedFile struct {
	MediaObjectID, RootFolderID int64
	RelPath                     string
}

// TagFieldChange is one field a write changed, with what the file said before and after.
type TagFieldChange struct{ Field, Before, After string }

// TagWrite is one logged change.
type TagWrite struct {
	ID int64
	TaggedFile
	TagFieldChange
	At, UndoneAt int64
	// Audio is the written file's audio stream MD5, empty when it was not known.
	Audio    string
	Replaced bool
}

// TagRun is what one run changed under one root folder.
type TagRun struct {
	ID, RootFolderID, Files, Fields, Undone, At int64
	RunID                                       string
	Kind                                        TagRunKind
}

// TagLog keeps what every tag write replaced, so it can be shown and undone.
type TagLog struct{ store *store.Store }

// NewTagLog builds it over an open library store.
func NewTagLog(opened *store.Store) TagLog { return TagLog{store: opened} }

// Add logs what a run changed in one file.
func (l TagLog) Add(ctx context.Context, runID string, kind TagRunKind, file TaggedFile, audio string, changes []TagFieldChange, at int64) error {
	if len(changes) == 0 {
		return nil
	}
	return l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, change := range changes {
			if err := queries.InsertTagWrite(ctx, librarydb.InsertTagWriteParams{
				RunID: runID, MediaObjectID: file.MediaObjectID, RootFolderID: file.RootFolderID, RelPath: file.RelPath,
				Field: change.Field, Before: change.Before, After: change.After, At: at, Audio: audio,
			}); err != nil {
				return err
			}
		}
		return queries.AddTagRun(ctx, librarydb.AddTagRunParams{
			RunID: runID, RootFolderID: file.RootFolderID, Kind: string(kind), Files: 1, Fields: int64(len(changes)), At: at,
		})
	})
}

// Forget takes back what was logged for a file whose tagged copy never replaced it.
func (l TagLog) Forget(ctx context.Context, runID string, file TaggedFile) error {
	return l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		key := librarydb.CountTagWritesOfRunFileParams{RunID: runID, RootFolderID: file.RootFolderID, MediaObjectID: file.MediaObjectID}
		writes, err := queries.CountTagWritesOfRunFile(ctx, key)
		if err != nil || writes == 0 {
			return err
		}
		if err := queries.DeleteTagWritesOfRunFile(ctx, librarydb.DeleteTagWritesOfRunFileParams(key)); err != nil {
			return err
		}
		return queries.TakeBackTagRunFile(ctx, librarydb.TakeBackTagRunFileParams{Writes: writes, RunID: runID, RootFolderID: file.RootFolderID})
	})
}

// pinnedValue matches no file, so the automatic writer holds a field a person retagged instead of putting its own value back.
const pinnedValue = "\x00pinned"

// WorkFiles are the files of a work that are present.
func (l TagLog) WorkFiles(ctx context.Context, workID int64) ([]TaggedFile, error) {
	rows, err := librarydb.New(l.store.Read()).ListWorkTagFiles(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: files of work %d: %w", workID, err)
	}
	out := make([]TaggedFile, len(rows))
	for i, row := range rows {
		out[i] = TaggedFile{MediaObjectID: row.MediaObjectID, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return out, nil
}

// TagHistory is what was ever logged for a file's id or the place it sits, not all of it necessarily about this file.
type TagHistory struct {
	rows []librarydb.ListTagWritesOfFileRow
}

// Empty is true when nothing was ever written there, and nothing has to be hashed to tell whose it was.
func (h TagHistory) Empty() bool { return len(h.rows) == 0 }

// History reads it.
func (l TagLog) History(ctx context.Context, file TaggedFile) (TagHistory, error) {
	rows, err := librarydb.New(l.store.Read()).ListTagWritesOfFile(ctx, librarydb.ListTagWritesOfFileParams{
		MediaObjectID: file.MediaObjectID, RootFolderID: file.RootFolderID, RelPath: file.RelPath,
	})
	if err != nil {
		return TagHistory{}, fmt.Errorf("library: tag writes of file %d: %w", file.MediaObjectID, err)
	}
	return TagHistory{rows: rows}, nil
}

// SameTaggedFile says whether a logged write was made to the file there now: the same audio, or where either audio is
// unknown the same object. A path alone never says so, because another file can take it.
func SameTaggedFile(loggedObject int64, loggedAudio string, object int64, audio string) bool {
	if loggedAudio != "" && audio != "" {
		return loggedAudio == audio
	}
	return loggedObject == object
}

// Wrote is what was last written to each field of the file with this audio, and whether a picture was ever embedded.
func (h TagHistory) Wrote(object int64, audio string) (map[string]string, bool) {
	var wrote map[string]string
	cover := false
	for _, row := range h.rows {
		if !SameTaggedFile(row.MediaObjectID, row.Audio, object, audio) {
			continue
		}
		if row.Field == TagFieldCover {
			cover = true
			continue
		}
		if wrote == nil {
			wrote = map[string]string{}
		}
		wrote[row.Field] = row.After
		if TagRunKind(row.Kind) == TagRunRetag {
			wrote[row.Field] = pinnedValue
		}
	}
	return wrote, cover
}

// Runs pages through the runs under the roots, newest first.
func (l TagLog) Runs(ctx context.Context, rootFolderIDs []int64, beforeID int64, limit int) ([]TagRun, error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, err
	}
	if beforeID <= 0 {
		beforeID = math.MaxInt64
	}
	rows, err := librarydb.New(l.store.Read()).ListTagRuns(ctx, librarydb.ListTagRunsParams{BeforeID: beforeID, RootFolderIds: string(roots), PageSize: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("library: tag runs: %w", err)
	}
	out := make([]TagRun, len(rows))
	for i, row := range rows {
		out[i] = TagRun{
			ID: row.ID, RunID: row.RunID, RootFolderID: row.RootFolderID, Kind: TagRunKind(row.Kind),
			Files: row.Files, Fields: row.Fields, Undone: row.Undone, At: row.At,
		}
	}
	return out, nil
}

// Since counts the fields still changed and the files touched by runs from at on.
func (l TagLog) Since(ctx context.Context, rootFolderIDs []int64, at int64) (fields, files int64, err error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return 0, 0, err
	}
	sum, err := librarydb.New(l.store.Read()).SumTagWritesSince(ctx, librarydb.SumTagWritesSinceParams{Since: at, RootFolderIds: string(roots)})
	if err != nil {
		return 0, 0, fmt.Errorf("library: tag writes since: %w", err)
	}
	return sum.Fields, sum.Files, nil
}

// OfRun pages through one run's changes under one root folder.
func (l TagLog) OfRun(ctx context.Context, runID string, rootFolderID, afterID int64, limit int) ([]TagWrite, error) {
	rows, err := librarydb.New(l.store.Read()).ListTagWritesOfRun(ctx, librarydb.ListTagWritesOfRunParams{
		RunID: runID, RootFolderID: rootFolderID, AfterID: afterID, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: tag writes of run: %w", err)
	}
	out := make([]TagWrite, len(rows))
	for i, row := range rows {
		out[i] = TagWrite{
			ID:             row.ID,
			TaggedFile:     TaggedFile{MediaObjectID: row.MediaObjectID, RootFolderID: row.RootFolderID, RelPath: row.RelPath},
			TagFieldChange: TagFieldChange{Field: row.Field, Before: row.Before, After: row.After},
			At:             row.At, UndoneAt: row.UndoneAt, Audio: row.Audio, Replaced: row.Replaced == 1,
		}
	}
	return out, nil
}

// SetUndone marks logged changes as put back at at, or with at 0 as written again.
func (l TagLog) SetUndone(ctx context.Context, runID string, rootFolderID int64, ids []int64, at int64) error {
	return l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		var changed int64
		for _, id := range ids {
			rows, err := queries.SetTagWriteUndone(ctx, librarydb.SetTagWriteUndoneParams{ID: id, UndoneAt: at})
			if err != nil {
				return err
			}
			changed += rows
		}
		if at == 0 {
			changed = -changed
		}
		return queries.CountTagRunUndone(ctx, librarydb.CountTagRunUndoneParams{Change: changed, RunID: runID, RootFolderID: rootFolderID})
	})
}

// Replaced marks changes whose file is no longer there to be put back.
func (l TagLog) Replaced(ctx context.Context, ids []int64) error {
	return l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, id := range ids {
			if err := queries.SetTagWriteReplaced(ctx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// CurrentPath is where a logged file sits now, else where it sat when it was written; found says the object is still there.
func (l TagLog) CurrentPath(ctx context.Context, file TaggedFile) (relPath string, found bool, err error) {
	relPath, err = librarydb.New(l.store.Read()).CurrentPathOfTagWrite(ctx, librarydb.CurrentPathOfTagWriteParams{
		MediaObjectID: file.MediaObjectID, RootFolderID: file.RootFolderID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return file.RelPath, false, nil
	}
	return relPath, err == nil, err
}
