package music

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// TagRestoreJobType puts a logged run's earlier tag values back, or writes them again.
const TagRestoreJobType = jobs.Type("music.tag_restore")

// TagRestoreDefinition is one restore; it is not retried, each value being guarded by what the file says.
var TagRestoreDefinition = jobs.Definition{Name: "Restoring tags", Type: TagRestoreJobType, Pool: jobs.PoolFiles, Mutating: true, MaxAttempts: 1}

// TagRestorePayload names what to restore: every file of the run under one root folder, or only those listed.
type TagRestorePayload struct {
	RunID        string  `json:"run_id"`
	RootFolderID int64   `json:"root_folder_id"`
	Files        []int64 `json:"files,omitempty"`
	// Redo writes the values again that an undo took back.
	Redo bool `json:"redo,omitempty"`
}

// TagRestoreActionKey deduplicates one request; other files of the same run are another request.
func TagRestoreActionKey(payload TagRestorePayload) string {
	return string(TagRestoreJobType) + ":" + payload.RunID + ":" + strconv.FormatInt(payload.RootFolderID, 10) + ":" + strconv.FormatBool(payload.Redo) +
		":" + choiceKey(slices.Sorted(slices.Values(payload.Files)))
}

// choiceKey stands for the files a person chose, so a second choice is not taken for the one still waiting.
func choiceKey[T any](chosen []T) string {
	encoded, err := json.Marshal(chosen)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:8])
}

// EnqueueTagRestore submits one restore.
func EnqueueTagRestore(ctx context.Context, queue *jobs.Queue, payload TagRestorePayload) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = queue.Enqueue(ctx, jobs.Request{Type: TagRestoreJobType, ActionKey: TagRestoreActionKey(payload), Priority: jobs.PriorityInteractive, Payload: encoded})
	return err
}

// restoreChunk is how many logged changes one read takes.
const restoreChunk = 200

// TagRestoreJob carries a restore out with the writer's own copy, check and swap.
type TagRestoreJob struct{ Writer *TagWritebackJob }

// Run implements jobs.Handler.
func (r TagRestoreJob) Run(ctx context.Context, job jobs.Job) error {
	var payload TagRestorePayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("music: restore tags: %w", err)
	}
	j := r.Writer
	roots, err := j.config.Roots(ctx)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(roots, func(root TagRoot) bool { return root.ID == payload.RootFolderID })
	if index < 0 {
		return errors.New("music: restore tags: the root folder is offline, read-only or not a music library's")
	}
	run := &tagRun{progress: job.Progress}
	var pending []library.TagWrite
	after := int64(0)
	for {
		page, err := j.config.Log.OfRun(ctx, payload.RunID, payload.RootFolderID, after, restoreChunk)
		if err != nil {
			return err
		}
		for _, one := range page {
			if len(payload.Files) > 0 && !slices.Contains(payload.Files, one.MediaObjectID) {
				continue
			}
			// A removed picture cannot be embedded again from the log, which holds only its checksum.
			if (one.UndoneAt != 0) != payload.Redo || (payload.Redo && one.Field == library.TagFieldCover) {
				continue
			}
			pending = append(pending, one)
		}
		if len(page) < restoreChunk {
			break
		}
		after = page[len(page)-1].ID
	}
	slices.SortStableFunc(pending, func(a, b library.TagWrite) int { return int(a.MediaObjectID - b.MediaObjectID) })
	for start := 0; start < len(pending); {
		end := start + 1
		for end < len(pending) && pending[end].MediaObjectID == pending[start].MediaObjectID {
			end++
		}
		if err := r.restoreFile(ctx, run, payload, roots[index], pending[start:end]); err != nil {
			return err
		}
		start = end
	}
	j.config.Logger.Info("tags restored", slog.String("run_id", payload.RunID), slog.Bool("redo", payload.Redo),
		slog.Int("files", run.written), slog.Int("unchanged", run.current), slog.Int("failed", run.failed), slog.Int("linked_to_a_download", run.waiting))
	return nil
}

// replaced leaves a file alone and says that what Solarr wrote to is not there any more.
func (r TagRestoreJob) replaced(ctx context.Context, run *tagRun, mediaObjectID int64, writes []library.TagWrite) error {
	run.failed++
	r.Writer.config.Logger.WarnContext(ctx, "tags not restored: the file was replaced", slog.Int64("media_object_id", mediaObjectID))
	ids := make([]int64, len(writes))
	for i, one := range writes {
		ids[i] = one.ID
	}
	return r.Writer.config.Log.Replaced(ctx, ids)
}

// restoreFile writes one file's earlier values, each only while the file still says what the log expects.
func (r TagRestoreJob) restoreFile(ctx context.Context, run *tagRun, payload TagRestorePayload, root TagRoot, writes []library.TagWrite) error {
	j := r.Writer
	file := writes[0].TaggedFile
	relPath, found, err := j.config.Log.CurrentPath(ctx, file)
	if err != nil {
		return err
	}
	file.RelPath = relPath
	filePath, info, lookErr := j.locate(root.Path, relPath)
	if errors.Is(lookErr, fs.ErrNotExist) {
		return r.replaced(ctx, run, file.MediaObjectID, writes)
	}
	if lookErr != nil {
		run.failed++
		j.config.Logger.WarnContext(ctx, "tags not restored: the file cannot be read", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", lookErr))
		return nil
	}
	audio, object := "", file.MediaObjectID
	if writes[0].Audio != "" {
		audio = j.audioOf(ctx, filePath)
	}
	if !found {
		// Only the path is left to go by, so the audio has to say it is still the same file.
		object = 0
	}
	if !library.SameTaggedFile(writes[0].MediaObjectID, writes[0].Audio, object, audio) {
		return r.replaced(ctx, run, file.MediaObjectID, writes)
	}
	edit := mediatool.TagEdit{Change: map[string]mediatool.TagChange{}}
	for _, one := range writes {
		switch {
		case one.Field == library.TagFieldCover:
			edit.Uncover = one.After
		case payload.Redo:
			edit.Change[one.Field] = mediatool.TagChange{Expect: one.Before, To: one.After}
		default:
			edit.Change[one.Field] = mediatool.TagChange{Expect: one.After, To: one.Before}
		}
	}
	planned, ready := j.prepare(ctx, run, file, filePath, root.Options, edit, info, nil)
	if !ready {
		return nil
	}
	return j.commit(ctx, run, "", []plannedWrite{planned}, func(_ int, result mediatool.TagResult, _ bool) error {
		if result.Err != nil {
			j.config.Logger.WarnContext(ctx, "tags not restored", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", result.Err))
			return nil //nolint:nilerr // commit counted it; one file must not stop the run
		}
		var done []int64
		for _, one := range writes {
			if slices.Contains(result.Changed, one.Field) {
				done = append(done, one.ID)
			}
		}
		at := j.config.Clock.Now().Unix()
		if payload.Redo {
			at = 0
		}
		return j.config.Log.SetUndone(ctx, payload.RunID, payload.RootFolderID, done, at)
	})
}

// locate is the file a logged write points at, or why it cannot be read.
func (j *TagWritebackJob) locate(rootPath, relPath string) (string, fsx.FileInfo, error) {
	filePath, err := mover.RootRelativePath(j.config.FS, rootPath, relPath)
	if err != nil {
		return "", fsx.FileInfo{}, err
	}
	info, err := j.config.FS.Lstat(filePath)
	return filePath, info, err
}
