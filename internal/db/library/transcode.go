package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
)

// TranscodeState is where a file stands in the conversion pipeline.
type TranscodeState string

// The states; the counters mirror one metric per state.
const (
	TranscodeNeeded    TranscodeState = "needed"
	TranscodeRunning   TranscodeState = "running"
	TranscodeDone      TranscodeState = "done"
	TranscodeNotNeeded TranscodeState = "not_needed"
	TranscodeFailed    TranscodeState = "failed"
	TranscodeBlocked   TranscodeState = "blocked"
)

// TranscodeStates lists every state, for seeding counters.
var TranscodeStates = []TranscodeState{TranscodeNeeded, TranscodeRunning, TranscodeDone, TranscodeNotNeeded, TranscodeFailed, TranscodeBlocked}

// transcodeChunk bounds one transaction (200 rows).
const transcodeChunk = 200

// ErrTranscodeState is a transition refused because the item was not in the state the caller expected.
var ErrTranscodeState = errors.New("library: the transcode item is not in the expected state")

// ErrNoTranscodeItem is an item asked for that was never judged.
var ErrNoTranscodeItem = errors.New("library: no such transcode item")

// TranscodeMetric is the counter metric of a state, in the scope "category:<id>".
func TranscodeMetric(state TranscodeState) string { return "transcode." + string(state) }

// nullableID reads zero as no row.
func nullableID(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: id != 0} }

func transcodeScope(categoryID int64) string { return fmt.Sprintf("category:%d", categoryID) }

// TranscodeItem is one judged audio or video file.
type TranscodeItem struct {
	MediaObjectID, CategoryID                                         int64
	Kind                                                              string
	State                                                             TranscodeState
	Lane                                                              string
	TargetID, SetupRevision                                           int64
	ReasonsJSON, PlanJSON, WarningsJSON, OverrideJSON                 string
	Attempts, Pass                                                    int64
	Interrupted                                                       bool
	FailureCode, LastError                                            string
	FoundAt, LastRunSeq                                               int64
	ReplaceStage, WorkPath                                            string
	OriginalRecycleID                                                 int64
	OriginalSizeBytes, ResultSizeBytes, ResultRatioPct, EncodeSeconds int64
	Engine                                                            string
	FinishedAt, UpdatedAt                                             int64
}

// JudgedTranscodeItem is what the analysis decided about one file.
type JudgedTranscodeItem struct {
	MediaObjectID, CategoryID, TargetID, SetupRevision int64
	Kind, Lane                                         string
	State                                              TranscodeState
	ReasonsJSON, PlanJSON, WarningsJSON                string
	// SizeRatioPct is the file's bitrate over the target's expected one in percent, 0 when unknown; FormatOnly says only a codec or container differs.
	SizeRatioPct int64
	FormatOnly   bool
}

// TranscodeItems keeps the judged files and the counters that mirror their states.
type TranscodeItems struct {
	store *store.Store
	clock clock.Clock
}

// NewTranscodeItems wraps an opened library database.
func NewTranscodeItems(opened *store.Store, cl clock.Clock) TranscodeItems {
	return TranscodeItems{store: opened, clock: cl}
}

func adjustState(ctx context.Context, queries *librarydb.Queries, categoryID int64, state TranscodeState, delta, now int64) error {
	return queries.AdjustCounter(ctx, librarydb.AdjustCounterParams{Scope: transcodeScope(categoryID), Metric: TranscodeMetric(state), Value: delta, UpdatedAt: now})
}

// Judge records the analysis of files; a running or finished item is left as it is (a converted file must stay restorable). Counters move in the same transaction.
func (t TranscodeItems) Judge(ctx context.Context, judged []JudgedTranscodeItem) error {
	now := t.clock.Now().Unix()
	for start := 0; start < len(judged); start += transcodeChunk {
		chunk := judged[start:min(start+transcodeChunk, len(judged))]
		err := t.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, item := range chunk {
				if err := t.judgeOne(ctx, queries, item, now); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: judge transcode items: %w", err)
		}
	}
	return nil
}

func (t TranscodeItems) judgeOne(ctx context.Context, queries *librarydb.Queries, item JudgedTranscodeItem, now int64) error {
	existing, err := queries.GetTranscodeItem(ctx, item.MediaObjectID)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if found && (TranscodeState(existing.State) == TranscodeRunning || TranscodeState(existing.State) == TranscodeDone) {
		return nil
	}
	err = queries.UpsertTranscodeItem(ctx, librarydb.UpsertTranscodeItemParams{
		MediaObjectID: item.MediaObjectID, CategoryID: item.CategoryID, Kind: item.Kind, State: string(item.State), Lane: item.Lane,
		TargetID: item.TargetID, SetupRevision: item.SetupRevision, ReasonsJson: item.ReasonsJSON, PlanJson: item.PlanJSON,
		WarningsJson: item.WarningsJSON, FoundAt: now, UpdatedAt: now,
		SizeRatioPct: item.SizeRatioPct, FormatOnly: boolToInt(item.FormatOnly),
	})
	if err != nil {
		return err
	}
	if found {
		if err := adjustState(ctx, queries, existing.CategoryID, TranscodeState(existing.State), -1, now); err != nil {
			return err
		}
	}
	return adjustState(ctx, queries, item.CategoryID, item.State, 1, now)
}

func itemOf(row librarydb.TranscodeItem) TranscodeItem {
	return TranscodeItem{
		MediaObjectID: row.MediaObjectID, CategoryID: row.CategoryID, Kind: row.Kind, State: TranscodeState(row.State), Lane: row.Lane,
		TargetID: row.TargetID, SetupRevision: row.SetupRevision, ReasonsJSON: row.ReasonsJson, PlanJSON: row.PlanJson,
		WarningsJSON: row.WarningsJson, OverrideJSON: row.OverrideJson, Attempts: row.Attempts, Pass: row.Pass, Interrupted: row.Interrupted == 1,
		FailureCode: row.FailureCode, LastError: row.LastError, FoundAt: row.FoundAt, LastRunSeq: row.LastRunSeq,
		ReplaceStage: row.ReplaceStage, WorkPath: row.WorkPath, OriginalRecycleID: row.OriginalRecycleID.Int64,
		OriginalSizeBytes: row.OriginalSizeBytes, ResultSizeBytes: row.ResultSizeBytes, ResultRatioPct: row.ResultRatioPct, Engine: row.Engine,
		EncodeSeconds: row.EncodeSeconds, FinishedAt: row.FinishedAt.Int64, UpdatedAt: row.UpdatedAt,
	}
}

// Get answers one item; false when the file was never judged.
func (t TranscodeItems) Get(ctx context.Context, mediaObjectID int64) (TranscodeItem, bool, error) {
	row, err := librarydb.New(t.store.Read()).GetTranscodeItem(ctx, mediaObjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return TranscodeItem{}, false, nil
	}
	if err != nil {
		return TranscodeItem{}, false, fmt.Errorf("library: transcode item %d: %w", mediaObjectID, err)
	}
	return itemOf(row), true, nil
}

// GetMany answers the items among the ids, by id, one read per chunk; an id with no item is absent.
func (t TranscodeItems) GetMany(ctx context.Context, mediaObjectIDs []int64) (map[int64]TranscodeItem, error) {
	items := make(map[int64]TranscodeItem, len(mediaObjectIDs))
	queries := librarydb.New(t.store.Read())
	for chunk := range slices.Chunk(unique(mediaObjectIDs), pendingChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, fmt.Errorf("library: transcode item ids: %w", err)
		}
		rows, err := queries.ListTranscodeItemsOf(ctx, string(raw))
		if err != nil {
			return nil, fmt.Errorf("library: %d transcode items: %w", len(chunk), err)
		}
		for _, row := range rows {
			items[row.MediaObjectID] = itemOf(row)
		}
	}
	return items, nil
}

// Transition changes an item from one state to another, applying mutate to its mutable fields, and moves the two counters in the same
// transaction; it refuses when the item is not in from.
func (t TranscodeItems) Transition(ctx context.Context, mediaObjectID int64, from, to TranscodeState, mutate func(*TranscodeItem)) error {
	now := t.clock.Now().Unix()
	err := t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return transition(ctx, librarydb.New(tx), mediaObjectID, from, to, mutate, now)
	})
	if err != nil {
		return fmt.Errorf("library: transcode item %d %s to %s: %w", mediaObjectID, from, to, err)
	}
	return nil
}

func transition(ctx context.Context, queries *librarydb.Queries, mediaObjectID int64, from, to TranscodeState, mutate func(*TranscodeItem), now int64) error {
	row, err := queries.GetTranscodeItem(ctx, mediaObjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoTranscodeItem
	}
	if err != nil {
		return err
	}
	if TranscodeState(row.State) != from {
		return ErrTranscodeState
	}
	item := itemOf(row)
	if mutate != nil {
		mutate(&item)
	}
	interrupted := int64(0)
	if item.Interrupted {
		interrupted = 1
	}
	err = queries.SetTranscodeItemState(ctx, librarydb.SetTranscodeItemStateParams{
		State: string(to), Lane: item.Lane, OverrideJson: item.OverrideJSON, Attempts: item.Attempts, Pass: item.Pass,
		Interrupted: interrupted, FailureCode: item.FailureCode, LastError: item.LastError, LastRunSeq: item.LastRunSeq, UpdatedAt: now,
		MediaObjectID: mediaObjectID,
	})
	if err != nil || from == to {
		return err
	}
	if err := adjustState(ctx, queries, item.CategoryID, from, -1, now); err != nil {
		return err
	}
	return adjustState(ctx, queries, item.CategoryID, to, 1, now)
}

// SetJudgement stores the reasons, plan and warnings a conversion's own analysis or check found.
func (t TranscodeItems) SetJudgement(ctx context.Context, mediaObjectID int64, reasonsJSON, planJSON, warningsJSON string) error {
	return t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetTranscodeItemJudgement(ctx, librarydb.SetTranscodeItemJudgementParams{
			ReasonsJson: reasonsJSON, PlanJson: planJSON, WarningsJson: warningsJSON, UpdatedAt: t.clock.Now().Unix(), MediaObjectID: mediaObjectID,
		})
	})
}

// ObjectPath is one place a file is in the library.
type ObjectPath struct {
	RootFolderID int64
	RelPath      string
	Missing      bool
}

// InRecycleBin reports a root-relative path inside a root's recycle bin, current or legacy.
func InRecycleBin(relPath string) bool {
	return strings.HasPrefix(relPath, RecycleBinDirectory+"/") || strings.HasPrefix(relPath, LegacyRecycleBinDirectory+"/")
}

// Paths answers every path of a file, the primary one first.
func (t TranscodeItems) Paths(ctx context.Context, mediaObjectID int64) ([]ObjectPath, error) {
	rows, err := librarydb.New(t.store.Read()).ListPathsForObject(ctx, mediaObjectID)
	if err != nil {
		return nil, fmt.Errorf("library: paths of file %d: %w", mediaObjectID, err)
	}
	recycled, err := librarydb.New(t.store.Read()).ObjectHasRecycleEntry(ctx, sql.NullInt64{Int64: mediaObjectID, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("library: recycle entries of file %d: %w", mediaObjectID, err)
	}
	var live, all []ObjectPath
	for _, row := range rows {
		// A recycled file is as good as gone: nothing converts bytes the bin holds.
		one := ObjectPath{RootFolderID: row.RootFolderID, RelPath: row.RelPath,
			Missing: row.MissingSince.Valid || recycled || InRecycleBin(row.RelPath)}
		all = append(all, one)
		if !one.Missing {
			live = append(live, one)
		}
	}
	// A file that moved keeps its old rows marked missing; they say nothing about where it is now.
	if len(live) > 0 {
		return live, nil
	}
	return all, nil
}

// ReplacedFile is a conversion that took the original's place: the new bytes, where they are, and how it went.
type ReplacedFile struct {
	MediaObjectID, RootFolderID int64
	OldRelPath, NewRelPath      string
	SizeBytes                   int64
	QuickHash                   string
	Result                      TranscodeResult
}

// ReplaceBytes gives the file its new size, hash and path and finishes its item, all in one transaction, so the
// library never holds the original's facts for the converted bytes; the probe measures the new bytes next.
func (t TranscodeItems) ReplaceBytes(ctx context.Context, replaced ReplacedFile) error {
	now := t.clock.Now().Unix()
	err := t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.SetMediaObjectContent(ctx, librarydb.SetMediaObjectContentParams{SizeBytes: replaced.SizeBytes, QuickHash: replaced.QuickHash, ID: replaced.MediaObjectID}); err != nil {
			return err
		}
		if replaced.NewRelPath != replaced.OldRelPath {
			if _, err := queries.RelocateLibraryPath(ctx, librarydb.RelocateLibraryPathParams{
				NewRootFolderID: replaced.RootFolderID, NewRelPath: replaced.NewRelPath, OldRootFolderID: replaced.RootFolderID, OldRelPath: replaced.OldRelPath,
			}); err != nil {
				return err
			}
		}
		if err := transition(ctx, queries, replaced.MediaObjectID, TranscodeRunning, TranscodeDone, func(item *TranscodeItem) {
			item.Interrupted, item.FailureCode, item.LastError = false, "", ""
		}, now); err != nil {
			return err
		}
		result := replaced.Result
		return queries.SetTranscodeItemResult(ctx, librarydb.SetTranscodeItemResultParams{
			OriginalRecycleID: nullableID(result.OriginalRecycleID), OriginalSizeBytes: result.OriginalSizeBytes, ResultSizeBytes: result.ResultSizeBytes,
			ResultRatioPct: result.ResultRatioPct, Engine: result.Engine, EncodeSeconds: result.EncodeSeconds,
			FinishedAt: sql.NullInt64{Int64: result.FinishedAt, Valid: result.FinishedAt != 0}, UpdatedAt: now, MediaObjectID: replaced.MediaObjectID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: replace the bytes of file %d: %w", replaced.MediaObjectID, err)
	}
	return nil
}

// ConvertedCopy is a conversion that could not replace its original (it sits on a read-only root): the converted file
// lies on a writable root of the same library as a file of its own.
type ConvertedCopy struct {
	OriginalID, RootFolderID int64
	RelPath                  string
	SizeBytes                int64
	QuickHash                string
	Result                   TranscodeResult
}

// AddConvertedCopy registers the converted file, gives it the original's place in every item and work, and finishes the
// original's item, all in one transaction. The original keeps its path and its row but no longer holds the role of an
// item's file, so nothing judges, plays or counts it; nothing here removes it. It answers the converted file's id.
func (t TranscodeItems) AddConvertedCopy(ctx context.Context, copied ConvertedCopy) (int64, error) {
	now := t.clock.Now().Unix()
	var created int64
	err := t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		id, err := queries.CreateMediaObject(ctx, librarydb.CreateMediaObjectParams{
			SizeBytes: copied.SizeBytes, QuickHash: copied.QuickHash, FirstSeenAt: now,
			Kind: sql.NullString{String: string(filekind.Of(copied.RelPath)), Valid: true},
		})
		if err != nil {
			return err
		}
		created = id
		if _, err := queries.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
			MediaObjectID: id, RootFolderID: copied.RootFolderID, RelPath: copied.RelPath, LinkKind: "primary", IsPrimary: 1, CreatedAt: now, LastSeenAt: now,
		}); err != nil {
			return err
		}
		if err := queries.CopyPrimaryRolesToObject(ctx, librarydb.CopyPrimaryRolesToObjectParams{NewID: id, AddedAt: now, OriginalID: copied.OriginalID}); err != nil {
			return err
		}
		if err := queries.DemotePrimaryRolesOfObject(ctx, copied.OriginalID); err != nil {
			return err
		}
		if err := queries.CopyWorkFilesToObject(ctx, librarydb.CopyWorkFilesToObjectParams{NewID: id, SeenAt: now, OriginalID: copied.OriginalID}); err != nil {
			return err
		}
		if err := queries.InsertTranscodeCopy(ctx, librarydb.InsertTranscodeCopyParams{OriginalID: copied.OriginalID, CopyID: id}); err != nil {
			return err
		}
		if err := transition(ctx, queries, copied.OriginalID, TranscodeRunning, TranscodeDone, func(item *TranscodeItem) {
			item.Interrupted, item.FailureCode, item.LastError = false, "", ""
		}, now); err != nil {
			return err
		}
		result := copied.Result
		return queries.SetTranscodeItemResult(ctx, librarydb.SetTranscodeItemResultParams{
			OriginalRecycleID: nullableID(0), OriginalSizeBytes: result.OriginalSizeBytes, ResultSizeBytes: result.ResultSizeBytes,
			ResultRatioPct: result.ResultRatioPct, Engine: result.Engine, EncodeSeconds: result.EncodeSeconds,
			FinishedAt: sql.NullInt64{Int64: result.FinishedAt, Valid: result.FinishedAt != 0}, UpdatedAt: now, MediaObjectID: copied.OriginalID,
		})
	})
	if err != nil {
		return 0, fmt.Errorf("library: add the converted copy of file %d: %w", copied.OriginalID, err)
	}
	return created, nil
}

// RestoredFile is a conversion undone: the original's bytes are back, and the item rests as not needed until a person retries it.
type RestoredFile struct {
	MediaObjectID, RootFolderID int64
	ResultRelPath, OriginalRel  string
	SizeBytes                   int64
	QuickHash, ReasonsJSON      string
}

// RestoreBytes gives the file the original's size, hash and path, moves its item from done to not needed with the reasons, and clears the
// result and the journal, all in one transaction, so a restart never sees half of it.
func (t TranscodeItems) RestoreBytes(ctx context.Context, restored RestoredFile) error {
	now := t.clock.Now().Unix()
	err := t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.SetMediaObjectContent(ctx, librarydb.SetMediaObjectContentParams{SizeBytes: restored.SizeBytes, QuickHash: restored.QuickHash, ID: restored.MediaObjectID}); err != nil {
			return err
		}
		if restored.OriginalRel != restored.ResultRelPath {
			if _, err := queries.RelocateLibraryPath(ctx, librarydb.RelocateLibraryPathParams{
				NewRootFolderID: restored.RootFolderID, NewRelPath: restored.OriginalRel, OldRootFolderID: restored.RootFolderID, OldRelPath: restored.ResultRelPath,
			}); err != nil {
				return err
			}
		}
		if err := transition(ctx, queries, restored.MediaObjectID, TranscodeDone, TranscodeNotNeeded, func(item *TranscodeItem) {
			item.Interrupted, item.FailureCode, item.LastError, item.Attempts, item.Pass = false, "", "", 0, 0
		}, now); err != nil {
			return err
		}
		if err := queries.SetTranscodeItemJudgement(ctx, librarydb.SetTranscodeItemJudgementParams{ReasonsJson: restored.ReasonsJSON, UpdatedAt: now, MediaObjectID: restored.MediaObjectID}); err != nil {
			return err
		}
		if err := queries.SetTranscodeItemResult(ctx, librarydb.SetTranscodeItemResultParams{UpdatedAt: now, MediaObjectID: restored.MediaObjectID}); err != nil {
			return err
		}
		return queries.SetTranscodeItemJournal(ctx, librarydb.SetTranscodeItemJournalParams{UpdatedAt: now, MediaObjectID: restored.MediaObjectID})
	})
	if err != nil {
		return fmt.Errorf("library: restore the bytes of file %d: %w", restored.MediaObjectID, err)
	}
	return nil
}

// TranscodeResult is what a finished conversion leaves on its item.
type TranscodeResult struct {
	OriginalRecycleID                                                 int64
	OriginalSizeBytes, ResultSizeBytes, ResultRatioPct, EncodeSeconds int64
	Engine                                                            string
	FinishedAt                                                        int64
}

// SetResult records the sizes, the engine and the recycled original of a finished conversion.
func (t TranscodeItems) SetResult(ctx context.Context, mediaObjectID int64, result TranscodeResult) error {
	return t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetTranscodeItemResult(ctx, librarydb.SetTranscodeItemResultParams{
			OriginalRecycleID: nullableID(result.OriginalRecycleID), OriginalSizeBytes: result.OriginalSizeBytes, ResultSizeBytes: result.ResultSizeBytes,
			ResultRatioPct: result.ResultRatioPct, Engine: result.Engine, EncodeSeconds: result.EncodeSeconds,
			FinishedAt: sql.NullInt64{Int64: result.FinishedAt, Valid: result.FinishedAt != 0}, UpdatedAt: t.clock.Now().Unix(), MediaObjectID: mediaObjectID,
		})
	})
}

// SetJournal records the stage of a replace a restart must finish or undo; an empty stage clears it.
func (t TranscodeItems) SetJournal(ctx context.Context, mediaObjectID int64, stage, workPath string, recycleID int64) error {
	return t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetTranscodeItemJournal(ctx, librarydb.SetTranscodeItemJournalParams{
			ReplaceStage: stage, WorkPath: workPath, OriginalRecycleID: nullableID(recycleID), UpdatedAt: t.clock.Now().Unix(), MediaObjectID: mediaObjectID,
		})
	})
}

// ObjectToAnalyze is a file the analysis has not judged against the current target and setup.
type ObjectToAnalyze struct {
	MediaObjectID, SizeBytes, RootFolderID int64
	Kind, RelPath                          string
}

// AnalyzeScope is which files one library judges: the files under its roots, minus those another type of its library
// owns on a root they share.
type AnalyzeScope struct {
	CategoryID int64
	RootIDs    []int64
	// SiblingIDs are the other types of the library attached to the same roots; empty for a root that is not shared.
	SiblingIDs []int64
	// TakesUnowned says a file no work of any sibling owns is this type's (one type of a shared root takes them).
	TakesUnowned bool
}

// ObjectsToAnalyze answers one page of files in the scope, after the given id, that need judging.
func (t TranscodeItems) ObjectsToAnalyze(ctx context.Context, scope AnalyzeScope, targetID, setupRevision, afterID, pageSize int64) ([]ObjectToAnalyze, error) {
	encoded, err := json.Marshal(scope.RootIDs)
	if err != nil {
		return nil, err
	}
	siblings, err := json.Marshal(append([]int64{}, scope.SiblingIDs...))
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(t.store.Read()).ListObjectsToAnalyze(ctx, librarydb.ListObjectsToAnalyzeParams{
		AfterID: afterID, RootIds: string(encoded), CategoryID: scope.CategoryID, SiblingIds: string(siblings), TakesUnowned: boolToInt(scope.TakesUnowned), TargetID: targetID, SetupRevision: setupRevision, PageSize: pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("library: files to analyse: %w", err)
	}
	out := make([]ObjectToAnalyze, len(rows))
	for i, row := range rows {
		out[i] = ObjectToAnalyze{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, Kind: row.Kind.String, RelPath: row.RelPath}
	}
	return out, nil
}

// TranscodeOrder is how a library's needed files are taken.
type TranscodeOrder string

// The orders a library can be worked in.
const (
	OrderAlphabetical TranscodeOrder = "alphabetical"
	OrderLargest      TranscodeOrder = "largest"
	OrderSmallest     TranscodeOrder = "smallest"
	OrderOldest       TranscodeOrder = "oldest"
	OrderNewest       TranscodeOrder = "newest"
	OrderFound        TranscodeOrder = "found"
	// OrderMostOverTarget leads with the files furthest above the target bitrate.
	OrderMostOverTarget TranscodeOrder = "most_over_target"
	// OrderLeastUnderTarget leads with the files that only need another format and sit closest under the target bitrate.
	OrderLeastUnderTarget TranscodeOrder = "least_under_target"
)

// TranscodePick is a candidate for the dispatcher.
type TranscodePick struct {
	MediaObjectID, LastRunSeq, RootFolderID int64
	Lane                                    string
	Interrupted                             bool
	RelPath                                 string
}

// Pick answers up to limit needed files of one library and kind in the order, interrupted ones first.
func (t TranscodeItems) Pick(ctx context.Context, order TranscodeOrder, categoryID int64, kind string, limit int64) ([]TranscodePick, error) {
	reader := librarydb.New(t.store.Read())
	var picks []TranscodePick
	add := func(id int64, lane string, seq, root, interrupted int64, path string) {
		picks = append(picks, TranscodePick{MediaObjectID: id, Lane: lane, LastRunSeq: seq, RootFolderID: root, Interrupted: interrupted == 1, RelPath: path})
	}
	var err error
	switch order {
	case OrderLargest:
		var rows []librarydb.PickNeededLargestRow
		rows, err = reader.PickNeededLargest(ctx, librarydb.PickNeededLargestParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	case OrderSmallest:
		var rows []librarydb.PickNeededSmallestRow
		rows, err = reader.PickNeededSmallest(ctx, librarydb.PickNeededSmallestParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	case OrderOldest:
		var rows []librarydb.PickNeededOldestRow
		rows, err = reader.PickNeededOldest(ctx, librarydb.PickNeededOldestParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	case OrderNewest:
		var rows []librarydb.PickNeededNewestRow
		rows, err = reader.PickNeededNewest(ctx, librarydb.PickNeededNewestParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	case OrderMostOverTarget:
		var rows []librarydb.PickNeededMostOverTargetRow
		rows, err = reader.PickNeededMostOverTarget(ctx, librarydb.PickNeededMostOverTargetParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	case OrderLeastUnderTarget:
		var rows []librarydb.PickNeededLeastUnderTargetRow
		rows, err = reader.PickNeededLeastUnderTarget(ctx, librarydb.PickNeededLeastUnderTargetParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	case OrderFound:
		var rows []librarydb.PickNeededFoundRow
		rows, err = reader.PickNeededFound(ctx, librarydb.PickNeededFoundParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	default:
		var rows []librarydb.PickNeededAlphabeticalRow
		rows, err = reader.PickNeededAlphabetical(ctx, librarydb.PickNeededAlphabeticalParams{CategoryID: categoryID, Kind: kind, Limit: limit})
		for _, r := range rows {
			add(r.MediaObjectID, r.Lane, r.LastRunSeq, r.RootFolderID, r.Interrupted, r.RelPath)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("library: pick transcode items: %w", err)
	}
	return picks, nil
}

// PickFarAway answers needed files from the far end of the alphabet outside one top-level folder (prefix ends in "/"; empty avoids nothing).
func (t TranscodeItems) PickFarAway(ctx context.Context, categoryID int64, kind string, avoidRootID int64, avoidPrefix string, limit int64) ([]TranscodePick, error) {
	rows, err := librarydb.New(t.store.Read()).PickNeededFarAway(ctx, librarydb.PickNeededFarAwayParams{
		CategoryID: categoryID, Kind: kind, AvoidRootID: avoidRootID, AvoidPrefix: avoidPrefix, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("library: pick far away transcode items: %w", err)
	}
	picks := make([]TranscodePick, len(rows))
	for i, r := range rows {
		picks[i] = TranscodePick{MediaObjectID: r.MediaObjectID, Lane: r.Lane, LastRunSeq: r.LastRunSeq, RootFolderID: r.RootFolderID, Interrupted: r.Interrupted == 1, RelPath: r.RelPath}
	}
	return picks, nil
}

// TranscodeFilter narrows the list the API shows; zero fields match everything.
type TranscodeFilter struct {
	CategoryID int64
	State      TranscodeState
	Kind       string
	Search     string
	AfterID    int64
	PageSize   int64
	// Sort (path, state, size, attempts) orders the page by that instead of the id; Offset is then the page's position.
	Sort       string
	Descending bool
	Offset     int64
}

// TranscodeListed is an item with where its file lies.
type TranscodeListed struct {
	Item         TranscodeItem
	RootFolderID int64
	RelPath      string
	// SizeBytes is the file's size now.
	SizeBytes int64
	// WorkID is the work the file belongs to, 0 for none.
	WorkID int64
}

// List answers one page of items by id.
func (t TranscodeItems) List(ctx context.Context, filter TranscodeFilter) ([]TranscodeListed, error) {
	if filter.Sort != "" {
		return t.listSorted(ctx, filter)
	}
	rows, err := librarydb.New(t.store.Read()).ListTranscodeItems(ctx, librarydb.ListTranscodeItemsParams{
		AfterID: filter.AfterID, CategoryID: filter.CategoryID, State: string(filter.State), Kind: filter.Kind, Search: filter.Search, PageSize: filter.PageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list transcode items: %w", err)
	}
	out := make([]TranscodeListed, len(rows))
	for i, row := range rows {
		out[i] = listedOf(row)
	}
	return out, nil
}

func (t TranscodeItems) listSorted(ctx context.Context, filter TranscodeFilter) ([]TranscodeListed, error) {
	descending := int64(0)
	if filter.Descending {
		descending = 1
	}
	rows, err := librarydb.New(t.store.Read()).ListTranscodeItemsSorted(ctx, librarydb.ListTranscodeItemsSortedParams{
		CategoryID: filter.CategoryID, State: string(filter.State), Kind: filter.Kind, Search: filter.Search,
		Descending: descending, Sort: filter.Sort, PageSize: filter.PageSize, PageOffset: filter.Offset,
	})
	if err != nil {
		return nil, fmt.Errorf("library: list transcode items sorted: %w", err)
	}
	out := make([]TranscodeListed, len(rows))
	for i, row := range rows {
		out[i] = listedOf(librarydb.ListTranscodeItemsRow(row))
	}
	return out, nil
}

// Recent answers the last converted files, newest first; a zero category or an empty kind matches everything.
func (t TranscodeItems) Recent(ctx context.Context, categoryID int64, kind string, limit int64) ([]TranscodeListed, error) {
	rows, err := librarydb.New(t.store.Read()).ListRecentTranscodedItems(ctx, librarydb.ListRecentTranscodedItemsParams{CategoryID: categoryID, Kind: kind, PageSize: limit})
	if err != nil {
		return nil, fmt.Errorf("library: recent transcoded items: %w", err)
	}
	out := make([]TranscodeListed, len(rows))
	for i, row := range rows {
		out[i] = listedOf(librarydb.ListTranscodeItemsRow(row))
	}
	return out, nil
}

// ListedByIDs answers the named items in the order of ids; an id with no judged file is left out.
func (t TranscodeItems) ListedByIDs(ctx context.Context, ids []int64) ([]TranscodeListed, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(t.store.Read()).ListTranscodeItemsByIDs(ctx, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("library: transcode items by id: %w", err)
	}
	byID := make(map[int64]TranscodeListed, len(rows))
	for _, row := range rows {
		byID[row.MediaObjectID] = listedOf(librarydb.ListTranscodeItemsRow(row))
	}
	out := make([]TranscodeListed, 0, len(ids))
	for _, id := range ids {
		if listed, found := byID[id]; found {
			out = append(out, listed)
		}
	}
	return out, nil
}

func listedOf(row librarydb.ListTranscodeItemsRow) TranscodeListed {
	return TranscodeListed{RootFolderID: row.RootFolderID, RelPath: row.RelPath, SizeBytes: row.SizeBytes, WorkID: row.WorkID, Item: itemOf(librarydb.TranscodeItem{
		MediaObjectID: row.MediaObjectID, CategoryID: row.CategoryID, Kind: row.Kind, State: row.State, Lane: row.Lane, TargetID: row.TargetID,
		SetupRevision: row.SetupRevision, ReasonsJson: row.ReasonsJson, PlanJson: row.PlanJson, WarningsJson: row.WarningsJson,
		OverrideJson: row.OverrideJson, Attempts: row.Attempts, Pass: row.Pass, Interrupted: row.Interrupted, FailureCode: row.FailureCode,
		LastError: row.LastError, FoundAt: row.FoundAt, LastRunSeq: row.LastRunSeq, ReplaceStage: row.ReplaceStage, WorkPath: row.WorkPath,
		OriginalRecycleID: row.OriginalRecycleID, OriginalSizeBytes: row.OriginalSizeBytes, ResultSizeBytes: row.ResultSizeBytes,
		ResultRatioPct: row.ResultRatioPct, Engine: row.Engine, EncodeSeconds: row.EncodeSeconds, FinishedAt: row.FinishedAt, UpdatedAt: row.UpdatedAt,
	})}
}

// Running answers the items a restart must settle: those that were converting when the process ended.
func (t TranscodeItems) Running(ctx context.Context) ([]TranscodeItem, error) {
	rows, err := librarydb.New(t.store.Read()).ListRunningTranscodeItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: running transcode items: %w", err)
	}
	out := make([]TranscodeItem, len(rows))
	for i, row := range rows {
		out[i] = TranscodeItem{MediaObjectID: row.MediaObjectID, CategoryID: row.CategoryID, Kind: row.Kind, State: TranscodeRunning, WorkPath: row.WorkPath, LastRunSeq: row.LastRunSeq}
	}
	return out, nil
}

// Journalled answers the items with a replace the process ended in the middle of.
func (t TranscodeItems) Journalled(ctx context.Context) ([]TranscodeItem, error) {
	rows, err := librarydb.New(t.store.Read()).ListJournalledTranscodeItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: journalled transcode items: %w", err)
	}
	out := make([]TranscodeItem, len(rows))
	for i, row := range rows {
		out[i] = TranscodeItem{MediaObjectID: row.MediaObjectID, CategoryID: row.CategoryID, Kind: row.Kind, State: TranscodeState(row.State), ReplaceStage: row.ReplaceStage, WorkPath: row.WorkPath, OriginalRecycleID: row.OriginalRecycleID.Int64}
	}
	return out, nil
}

// ResetFailed gives every failed item of a target another chance, once: the counters follow in the same transaction.
func (t TranscodeItems) ResetFailed(ctx context.Context, targetID int64) error {
	now := t.clock.Now().Unix()
	return t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		counts, err := queries.CountFailedTranscodeItemsByCategory(ctx, targetID)
		if err != nil {
			return err
		}
		if err := queries.ResetFailedTranscodeItems(ctx, librarydb.ResetFailedTranscodeItemsParams{UpdatedAt: now, TargetID: targetID}); err != nil {
			return err
		}
		for _, count := range counts {
			if err := adjustState(ctx, queries, count.CategoryID, TranscodeFailed, -count.Total, now); err != nil {
				return err
			}
			if err := adjustState(ctx, queries, count.CategoryID, TranscodeNeeded, count.Total, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// Counts answers the true number of items per state, counted from the rows; zero category means every library.
func (t TranscodeItems) Counts(ctx context.Context, categoryID int64) (map[TranscodeState]int64, error) {
	rows, err := librarydb.New(t.store.Read()).CountTranscodeItemsByState(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: count transcode items: %w", err)
	}
	counts := make(map[TranscodeState]int64, len(TranscodeStates))
	for _, state := range TranscodeStates {
		counts[state] = 0
	}
	for _, row := range rows {
		counts[TranscodeState(row.State)] = row.Total
	}
	return counts, nil
}

// ReconcileCounters corrects each scope's transcode counters to the rows; the counters drift because items can vanish with their media object.
func (t TranscodeItems) ReconcileCounters(ctx context.Context, scopes []ReconcileScope) ([]Correction, error) {
	var corrections []Correction
	for _, scope := range scopes {
		truth, err := t.Counts(ctx, scope.CategoryID)
		if err != nil {
			return nil, err
		}
		stored, err := NewCounters(t.store).Counters(ctx, scope.Scope)
		if err != nil {
			return nil, err
		}
		now := t.clock.Now().Unix()
		err = t.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			writer := librarydb.New(tx)
			for _, state := range TranscodeStates {
				metric, value := TranscodeMetric(state), truth[state]
				was, wasSet := stored[metric]
				if wasSet && was == value {
					continue
				}
				if err := writer.SetCounter(ctx, librarydb.SetCounterParams{Scope: scope.Scope, Metric: metric, Value: value, UpdatedAt: now}); err != nil {
					return err
				}
				corrections = append(corrections, Correction{Scope: scope.Scope, Metric: metric, Was: was, WasSet: wasSet, Now: value})
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("library: reconcile transcode counters %s: %w", scope.Scope, err)
		}
	}
	return corrections, nil
}

// TranscodeHealth is how one kind of conversion is doing; times are unix seconds, zero for none.
type TranscodeHealth struct {
	Kind                                                        string
	ConsecutiveFailures                                         int64
	Mode                                                        string
	ProbesLeft, BackoffStep, BackoffUntil, LastFailedID, RunSeq int64
	LastError                                                   string
}

// Health answers the health of a kind; a kind never saved is healthy.
func (t TranscodeItems) Health(ctx context.Context, kind string) (TranscodeHealth, error) {
	row, err := librarydb.New(t.store.Read()).GetTranscodeHealth(ctx, kind)
	if errors.Is(err, sql.ErrNoRows) {
		return TranscodeHealth{Kind: kind, Mode: "ok"}, nil
	}
	if err != nil {
		return TranscodeHealth{}, fmt.Errorf("library: transcode health: %w", err)
	}
	return TranscodeHealth{
		Kind: row.Kind, ConsecutiveFailures: row.ConsecutiveFailures, Mode: row.Mode, ProbesLeft: row.ProbesLeft, BackoffStep: row.BackoffStep,
		BackoffUntil: row.BackoffUntil.Int64, LastFailedID: row.LastFailedID, LastError: row.LastError, RunSeq: row.RunSeq,
	}, nil
}

// SaveHealth stores the health of a kind.
func (t TranscodeItems) SaveHealth(ctx context.Context, health TranscodeHealth) error {
	return t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertTranscodeHealth(ctx, librarydb.UpsertTranscodeHealthParams{
			Kind: health.Kind, ConsecutiveFailures: health.ConsecutiveFailures, Mode: health.Mode, ProbesLeft: health.ProbesLeft,
			BackoffStep: health.BackoffStep, BackoffUntil: sql.NullInt64{Int64: health.BackoffUntil, Valid: health.BackoffUntil != 0},
			LastFailedID: health.LastFailedID, LastError: health.LastError, RunSeq: health.RunSeq,
		})
	})
}

// OriginalsKept is the bytes of originals still in the recycle bin after a conversion.
func (t TranscodeItems) OriginalsKept(ctx context.Context) (int64, error) {
	total, err := librarydb.New(t.store.Read()).SumTranscodeOriginals(ctx)
	if err != nil {
		return 0, fmt.Errorf("library: kept originals: %w", err)
	}
	return total, nil
}

// DoneRatios answers the result-to-target bitrate ratios (percent) of a library's newest converted files.
func (t TranscodeItems) DoneRatios(ctx context.Context, categoryID int64) ([]int64, error) {
	ratios, err := librarydb.New(t.store.Read()).ListTranscodeDoneRatios(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: done ratios: %w", err)
	}
	return ratios, nil
}

// OriginalsHeld is how many originals the bin keeps after a conversion and when the first one expires (0 when none).
func (t TranscodeItems) OriginalsHeld(ctx context.Context) (count, nextExpiry int64, err error) {
	row, err := librarydb.New(t.store.Read()).CountTranscodeOriginals(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("library: kept originals count: %w", err)
	}
	return row.Kept, row.NextExpiry, nil
}

// OriginalExpiries answers, per recycle bin id, when the entry expires; an entry gone or restored is absent.
func (t TranscodeItems) OriginalExpiries(ctx context.Context, recycleIDs []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(recycleIDs) == 0 {
		return out, nil
	}
	rows, err := librarydb.New(t.store.Read()).ListTranscodeOriginalExpiries(ctx, recycleIDs)
	if err != nil {
		return nil, fmt.Errorf("library: kept original expiries: %w", err)
	}
	for _, row := range rows {
		out[row.ID] = row.ExpiresAt
	}
	return out, nil
}

// KeptOriginal is one converted file's original in the recycle bin.
type KeptOriginal struct {
	RecycleID     int64
	MediaObjectID int64
	SizeBytes     int64
	RecycledAt    int64
}

// OldestOriginals answers the oldest kept originals, for the size cap to drop.
func (t TranscodeItems) OldestOriginals(ctx context.Context, limit int64) ([]KeptOriginal, error) {
	rows, err := librarydb.New(t.store.Read()).ListOldestTranscodeOriginals(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("library: oldest kept originals: %w", err)
	}
	out := make([]KeptOriginal, len(rows))
	for i, row := range rows {
		out[i] = KeptOriginal{RecycleID: row.ID, MediaObjectID: row.MediaObjectID.Int64, SizeBytes: row.SizeBytes, RecycledAt: row.RecycledAt}
	}
	return out, nil
}

// ObjectFacts is what the probe measured of one file; Measured is false for a file the probe has not read yet.
type ObjectFacts struct {
	MediaObjectID, SizeBytes, DurationMs, Width, Height, VideoBitrate, AudioBitrate, OverallBitrate int64
	Measured                                                                                        bool
	VideoCodec, HDR, AudioCodec, AudioChannels, ScanType, Container                                 string
	BitDepth, SampleRate                                                                            int64
	FrameRate                                                                                       float64
	// AudioLanguages and SubtitleLanguages are two-letter codes.
	AudioLanguages, SubtitleLanguages []string
}

// Facts answers what is known of the given files, keyed by id.
func (t TranscodeItems) Facts(ctx context.Context, ids []int64) (map[int64]ObjectFacts, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(t.store.Read()).ListTranscodeFacts(ctx, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("library: transcode facts: %w", err)
	}
	out := make(map[int64]ObjectFacts, len(rows))
	for _, row := range rows {
		facts := ObjectFacts{
			MediaObjectID: row.ID, SizeBytes: row.SizeBytes, DurationMs: row.DurationMs.Int64, Width: row.Width.Int64, Height: row.Height.Int64,
			VideoBitrate: row.VideoBitrate.Int64, AudioBitrate: row.AudioBitrate.Int64, OverallBitrate: row.OverallBitrate.Int64,
			Measured: row.MeasuredAttributesID.Valid, VideoCodec: row.VideoCodec.String, HDR: row.Hdr.String, AudioCodec: row.AudioCodec.String,
			AudioChannels: row.AudioChannels.String, ScanType: row.ScanType.String, Container: row.Container.String,
			BitDepth: row.BitDepth.Int64, SampleRate: row.SampleRate.Int64, FrameRate: row.FrameRate.Float64,
		}
		_ = json.Unmarshal([]byte(row.Languages.String), &facts.AudioLanguages)
		_ = json.Unmarshal([]byte(row.Subtitles.String), &facts.SubtitleLanguages)
		out[row.ID] = facts
	}
	return out, nil
}

// Interlace is what idet found of a video file, kept with the media object for the size it was measured at; found is
// false for a file never measured or measured at another size.
func (t TranscodeItems) Interlace(ctx context.Context, mediaObjectID, sizeBytes int64) (interlaced, found bool, err error) {
	row, err := librarydb.New(t.store.Read()).GetMediaObjectInterlace(ctx, mediaObjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("library: interlace of file %d: %w", mediaObjectID, err)
	}
	return row.Interlaced == 1, row.SizeBytes == sizeBytes, nil
}

// SetInterlace records what idet found of a video file at its size.
func (t TranscodeItems) SetInterlace(ctx context.Context, mediaObjectID, sizeBytes int64, interlaced bool) error {
	err := t.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetMediaObjectInterlace(ctx, librarydb.SetMediaObjectInterlaceParams{
			MediaObjectID: mediaObjectID, SizeBytes: sizeBytes, Interlaced: boolToInt(interlaced),
		})
	})
	if err != nil {
		return fmt.Errorf("library: record the interlace of file %d: %w", mediaObjectID, err)
	}
	return nil
}

// ConvertedCopyPath is where the converted file of a read-only original lies; false for a conversion done in place.
func (t TranscodeItems) ConvertedCopyPath(ctx context.Context, originalID int64) (rootFolderID int64, relPath string, found bool, err error) {
	row, err := librarydb.New(t.store.Read()).GetTranscodeCopyPath(ctx, originalID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, fmt.Errorf("library: converted copy of file %d: %w", originalID, err)
	}
	return row.RootFolderID, row.RelPath, true, nil
}

// RestoreFromCopy makes the read-only original the item's file again: the converted copy loses its place in every item
// and work (its file goes to the recycle bin by the caller), and the item rests as not needed until a person retries it.
func (t TranscodeItems) RestoreFromCopy(ctx context.Context, originalID int64, reasonsJSON string) error {
	now := t.clock.Now().Unix()
	err := t.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		row, err := queries.GetTranscodeCopyPath(ctx, originalID)
		if err != nil {
			return err
		}
		if err := queries.DeleteFileRoles(ctx, row.CopyID); err != nil {
			return err
		}
		if err := queries.DeleteWorkFilesOfObject(ctx, row.CopyID); err != nil {
			return err
		}
		if err := queries.PromoteOriginalRoles(ctx, originalID); err != nil {
			return err
		}
		if err := queries.DeleteTranscodeCopy(ctx, originalID); err != nil {
			return err
		}
		if err := transition(ctx, queries, originalID, TranscodeDone, TranscodeNotNeeded, func(item *TranscodeItem) {
			item.Interrupted, item.FailureCode, item.LastError, item.Attempts, item.Pass = false, "", "", 0, 0
		}, now); err != nil {
			return err
		}
		if err := queries.SetTranscodeItemJudgement(ctx, librarydb.SetTranscodeItemJudgementParams{ReasonsJson: reasonsJSON, UpdatedAt: now, MediaObjectID: originalID}); err != nil {
			return err
		}
		return queries.SetTranscodeItemResult(ctx, librarydb.SetTranscodeItemResultParams{UpdatedAt: now, MediaObjectID: originalID})
	})
	if err != nil {
		return fmt.Errorf("library: restore file %d from its converted copy: %w", originalID, err)
	}
	return nil
}
