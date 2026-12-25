// Package scan walks library roots and reports what has changed, cheapest layer
// first (section 10.4). At ADR-22's 500k files a full rescan is not an answer.
package scan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// DefaultBatchSize is how many files one emitted batch carries, matching ADR-3's
// bulk chunk so a commit stays inside the transaction budget (Invariant 2).
const DefaultBatchSize = 200

// State is a sweep's persisted progress. A scan across 500k files is a job with
// progress, not a function call: a restart continues from the last committed batch
// (section 10.4, ADR-3).
type State struct {
	// SweptThrough is the watermark: when the last completed sweep started (not ended, not the newest mtime), because a directory written during the sweep, after the walk passed it, would otherwise sit behind it and never be read; older directories are not re-read.
	SweptThrough time.Time

	// Cursor is the last directory whose files were committed, relative to the root; empty starts over. Compare with comparePaths, not string order: the walk visits a subtree before the next sibling, and "a-b" < "a/c" as strings.
	Cursor string
}

// Found is one file the sweep saw. Size and ModTime come from the directory walk,
// which is the cheap layer -- deciding whether the bytes changed is stat
// verification's job, one layer down.
type Found struct {
	RelPath   string
	SizeBytes int64
	ModTime   time.Time
}

// Batch is one directory's changed files, sized so a commit is bounded. A directory
// with more files than the batch size yields several batches, all naming it.
type Batch struct {
	// Directory is relative to the root, "" for the root itself.
	Directory string
	Files     []Found
	// Partial is set when more of Directory's files follow in a later batch, so the cursor must not pass it yet.
	Partial bool
	// Listed is every file name the directory held, before Include and the watermark: the evidence for what is gone.
	// Only ReadDirectory sets it.
	Listed []string
	// Vanished is set when the directory itself no longer exists. Only ReadDirectory sets it.
	Vanished bool
}

// Result is what one sweep did.
type Result struct {
	// State is what to persist. On a cancelled sweep it resumes where this stopped;
	// on a completed one the watermark has moved.
	State State
	// Completed is false when the sweep was cancelled part-way, which is what
	// distinguishes "resume here" from "the watermark is now valid".
	Completed bool

	DirectoriesVisited int
	DirectoriesRead    int
	FilesFound         int
	// ListingWait is how long the walk itself stood waiting for a directory to be listed.
	ListingWait time.Duration
	// EmptyDirectories are the directories below the root the walk found with nothing in them,
	// capped at maxEmptyDirectories; a library's "Delete empty folders" acts on them.
	EmptyDirectories []string
}

const maxEmptyDirectories = 10000

// Options tune one sweep.
type Options struct {
	// BatchSize defaults to DefaultBatchSize.
	BatchSize int
	// Full ignores the watermark and reads every directory. It is the answer to
	// "the last sweep was interrupted in a way I do not trust", and to a first scan.
	Full bool
	// Include decides whether a file is worth reporting at all. A nil Include takes
	// everything, which is what a caller with no media-type opinion wants.
	Include func(relPath string) bool `json:"-"`
	// GatherFiles, above zero, holds whole directories back until about this many files are together, and emits them as
	// one batch named after the last: a library of one file per folder is otherwise one lookup per batch.
	GatherFiles int
	// OnDirectoryRead, when set, is told every directory the walk read in full with the relative paths of all its
	// files; an incremental sweep uses it to notice files that left a directory whose mtime moved.
	OnDirectoryRead func(ctx context.Context, directory string, listed []string) error `json:"-"`
	// OnPassed, when set, is told every directory the walk moved past without reading a file from it, in walk order, so a
	// caller can persist the place of a slice that ends inside a long run of unchanged directories.
	OnPassed func(ctx context.Context, directory string) error `json:"-"`
	// OnUnreadable, when set, is told every directory below the root the walk may not read; it is skipped, so one
	// folder of another owner (lost+found) does not stop the whole library. Nil fails the sweep instead.
	OnUnreadable func(ctx context.Context, directory string, err error) error `json:"-"`
	// RemoveStaleInFlight deletes Solarr's own work-in-progress files that a kill left behind; only for a root that is writable.
	RemoveStaleInFlight bool
}

// Sweeper walks one root folder.
type Sweeper struct {
	fsys  fsx.FS
	clock clock.Clock
}

// NewSweeper builds one over a filesystem and the injected clock (ADR-17).
func NewSweeper(fsys fsx.FS, cl clock.Clock) Sweeper { return Sweeper{fsys: fsys, clock: cl} }

// Sweep walks root and calls emit per batch of files in a directory changed since state.SweptThrough; an emit error stops it with progress kept, and the whole tree is traversed because a directory's mtime ignores grandchildren, only reading is skipped.
func (s Sweeper) Sweep(
	ctx context.Context,
	root string,
	state State,
	options Options,
	emit func(context.Context, Batch) error,
) (Result, error) {
	if options.BatchSize <= 0 {
		options.BatchSize = DefaultBatchSize
	}
	if !path.IsAbs(root) {
		return Result{}, fmt.Errorf("scan: root %q must be absolute", root)
	}

	// Taken before the walk, and it is what a completed sweep stores: see State.
	startedAt := s.clock.Now()

	walk := &sweep{
		sweeper: s, root: root, options: options,
		watermark: state.SweptThrough, resumeFrom: state.Cursor, cursor: state.Cursor,
		emit: emit,
	}
	if options.Full {
		walk.watermark = time.Time{}
	}

	walk.ahead = newReadAhead(ctx, walk)
	walk.ahead.schedule(&listing{}, []string{""})
	err := walk.directory(ctx, "")
	walk.ahead.close()
	if err == nil {
		err = walk.flushGathered(ctx)
	}
	result := Result{
		State:              State{SweptThrough: state.SweptThrough, Cursor: walk.cursor},
		DirectoriesVisited: walk.visited,
		DirectoriesRead:    walk.read,
		FilesFound:         walk.files,
		ListingWait:        walk.listingWait,
		EmptyDirectories:   walk.empty,
	}
	if err != nil {
		return result, err
	}

	// A completed sweep has no unfinished business, so the cursor clears and the
	// watermark moves to when this one began.
	result.Completed = true
	result.State = State{SweptThrough: startedAt}
	return result, nil
}

// sweep is one run's mutable state, kept off Sweeper so a Sweeper is reusable and
// safe to share.
type sweep struct {
	sweeper Sweeper
	root    string
	options Options
	emit    func(context.Context, Batch) error

	// watermark is what this sweep compares directory mtimes against.
	watermark time.Time
	// resumeFrom is the cursor an interrupted sweep left behind, and never moves.
	// Kept separate from cursor so progress made now can never be mistaken for
	// work already done.
	resumeFrom string
	// cursor is the last directory committed by this run.
	cursor string

	// gathered is the files of whole directories waiting for Options.GatherFiles.
	gathered Batch
	ahead    *readAhead

	visited int
	read    int
	files   int
	empty   []string

	listingWait time.Duration
}

func (w *sweep) directory(ctx context.Context, relative string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	absolute := w.root
	if relative != "" {
		absolute = path.Join(w.root, relative)
	}

	asked := w.sweeper.clock.Now()
	listed := w.ahead.take(ctx, relative)
	w.listingWait += w.sweeper.clock.Now().Sub(asked)
	// A directory that vanished mid-sweep is not a failed sweep. Section 10.4 is explicit that absence is reported,
	// never acted on as deletion here.
	if listed.gone {
		return nil
	}
	if refused := cmp.Or(listed.statErr, listed.readErr); relative != "" && w.options.OnUnreadable != nil && errors.Is(refused, fs.ErrPermission) {
		if err := w.options.OnUnreadable(ctx, relative, refused); err != nil {
			return err
		}
		return w.passed(ctx, relative)
	}
	if listed.statErr != nil {
		return fmt.Errorf("scan: stat %q: %w", absolute, listed.statErr)
	}
	w.visited++
	if listed.readErr != nil {
		if errors.Is(listed.readErr, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("scan: read %q: %w", absolute, listed.readErr)
	}
	if len(listed.entries) == 0 && relative != "" && len(w.empty) < maxEmptyDirectories {
		w.empty = append(w.empty, relative)
	}

	var children []string
	for _, entry := range listed.entries {
		// Recycled files have left the library; walking them would bring them back.
		if !entry.IsDir || (relative == "" && (entry.Name == library.RecycleBinDirectory || entry.Name == library.LegacyRecycleBinDirectory)) {
			continue
		}
		child := path.Join(relative, entry.Name)
		if w.finishedBefore(child) {
			continue
		}
		children = append(children, child)
	}
	w.ahead.schedule(listed, children)

	if err := w.filesIn(ctx, relative, absolute, listed); err != nil {
		return err
	}
	for _, child := range children {
		if err := w.directory(ctx, child); err != nil {
			return err
		}
	}
	return nil
}

// finishedBefore says a resumed walk already swept a whole subtree: it sorts before the cursor and does not hold it.
func (w *sweep) finishedBefore(relative string) bool {
	return w.resumeFrom != "" && comparePaths(relative, w.resumeFrom) < 0 && !strings.HasPrefix(w.resumeFrom, relative+"/")
}

// reads answers whether the walk reads a directory's files, or the watermark or the resume cursor says they were
// already dealt with.
func (w *sweep) reads(next *listing) bool {
	// Already committed by the interrupted run this is resuming.
	if w.resumeFrom != "" && comparePaths(next.relative, w.resumeFrom) <= 0 {
		return false
	}
	// A directory whose mtime predates the last sweep's start gained, lost and renamed nothing, so nothing is read; not-after rather than before, since over-reading is recoverable and missing a change is not.
	return w.options.Full || next.arrived || w.changedSince(next.info.ModTime)
}

func (w *sweep) changedSince(at time.Time) bool { return !at.Before(w.watermark) }

// filesIn emits this directory's files when the walk reads it.
func (w *sweep) filesIn(ctx context.Context, relative, absolute string, listed *listing) error {
	if !w.reads(listed) {
		// Passing an unread directory is progress too, or a long walk over unchanged directories never resumes past them.
		return w.passed(ctx, relative)
	}
	w.read++
	if w.options.OnDirectoryRead != nil && !w.options.Full {
		if err := w.options.OnDirectoryRead(ctx, relative, listedNames(relative, listed)); err != nil {
			return err
		}
	}

	batch := Batch{Directory: relative}
	for _, file := range listed.files {
		if file.err != nil {
			// Vanished between the read and the stat, which is routine on a live
			// library and not a reason to fail the sweep.
			if errors.Is(file.err, fs.ErrNotExist) {
				continue
			}
			return fmt.Errorf("scan: stat %q: %w", path.Join(absolute, file.name), file.err)
		}
		batch.Files = append(batch.Files, Found{
			RelPath: path.Join(relative, file.name), SizeBytes: file.info.Size, ModTime: file.info.ModTime,
		})
		if len(batch.Files) == w.options.BatchSize {
			if err := w.flushGathered(ctx); err != nil {
				return err
			}
			batch.Partial = true
			if err := w.commit(ctx, batch); err != nil {
				return err
			}
			batch.Files, batch.Partial = nil, false
		}
	}
	// A directory whose files were all filtered out still counts as swept: the
	// cursor has to advance past it or a resume would read it again forever.
	if len(batch.Files) == 0 {
		if len(w.gathered.Files) > 0 {
			w.gathered.Directory = relative
			return nil
		}
		return w.passed(ctx, relative)
	}
	if w.options.GatherFiles <= 0 {
		return w.commit(ctx, batch)
	}
	w.gathered.Directory = relative
	w.gathered.Files = append(w.gathered.Files, batch.Files...)
	if len(w.gathered.Files) < w.options.GatherFiles {
		return nil
	}
	return w.flushGathered(ctx)
}

// listedNames are the relative paths of every file in a listing, whatever Include thinks of them.
func listedNames(relative string, listed *listing) []string {
	var names []string
	for _, entry := range listed.entries {
		if !entry.IsDir && !fsx.IsInFlightName(entry.Name) {
			names = append(names, path.Join(relative, entry.Name))
		}
	}
	return names
}

// passed moves the cursor over a directory nothing was read from; files still gathered keep it behind them until flushed.
func (w *sweep) passed(ctx context.Context, relative string) error {
	if len(w.gathered.Files) > 0 {
		w.gathered.Directory = relative
		return nil
	}
	if comparePaths(relative, w.cursor) > 0 {
		w.cursor = relative
		if w.options.OnPassed != nil {
			return w.options.OnPassed(ctx, relative)
		}
	}
	return nil
}

// flushGathered emits the directories held back; the cursor passes them only once they are committed.
func (w *sweep) flushGathered(ctx context.Context) error {
	if len(w.gathered.Files) == 0 {
		return nil
	}
	batch := w.gathered
	w.gathered = Batch{}
	return w.commit(ctx, batch)
}

// Directory implements Walker.
func (s Sweeper) Directory(_ context.Context, root, relative string, include func(relPath string) bool) (Batch, error) {
	return s.ReadDirectory(root, relative, include)
}

// ReadDirectory lists the files directly inside one directory under root, the
// way a sweep would, but alone: no watermark, no cursor, no subdirectories. A
// directory that no longer exists is an empty batch marked Vanished, not an error.
func (s Sweeper) ReadDirectory(root, relative string, include func(relPath string) bool) (Batch, error) {
	absolute := path.Join(root, relative)
	entries, err := s.fsys.ReadDir(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return Batch{Directory: relative, Vanished: true}, nil
	}
	if err != nil {
		return Batch{}, fmt.Errorf("scan: read %q: %w", absolute, err)
	}

	batch := Batch{Directory: relative}
	for _, entry := range entries {
		if entry.IsDir || fsx.IsInFlightName(entry.Name) {
			continue
		}
		childRelative := path.Join(relative, entry.Name)
		batch.Listed = append(batch.Listed, childRelative)
		if include != nil && !include(childRelative) {
			continue
		}
		child, err := s.fsys.Stat(path.Join(absolute, entry.Name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Batch{}, fmt.Errorf("scan: stat %q: %w", path.Join(absolute, entry.Name), err)
		}
		batch.Files = append(batch.Files, Found{RelPath: childRelative, SizeBytes: child.Size, ModTime: child.ModTime})
	}
	return batch, nil
}

// comparePaths orders relative paths as the walk visits them, segment by segment (a directory before its contents and later siblings); plain string order puts "a-b" before "a/c" ('-' is below '/') and would skip a sibling on resume.
func comparePaths(left, right string) int {
	leftSegments := splitPath(left)
	rightSegments := splitPath(right)
	for index := range min(len(leftSegments), len(rightSegments)) {
		if order := strings.Compare(leftSegments[index], rightSegments[index]); order != 0 {
			return order
		}
	}
	return cmp.Compare(len(leftSegments), len(rightSegments))
}

func splitPath(relative string) []string {
	if relative == "" {
		return nil
	}
	return strings.Split(relative, "/")
}

func (w *sweep) commit(ctx context.Context, batch Batch) error {
	if err := w.emit(ctx, batch); err != nil {
		return err
	}
	w.files += len(batch.Files)
	// Only after the caller has committed: the cursor means "everything up to
	// here is durable", so advancing it first would skip a batch on restart.
	if !batch.Partial {
		w.cursor = batch.Directory
	}
	return nil
}

// HasEntries says whether a directory can be listed and is not empty: a root that is not is more likely an unmounted
// share than a library with every folder deleted.
func (s Sweeper) HasEntries(directory string) bool {
	entries, err := s.fsys.ReadDir(directory)
	return err == nil && len(entries) > 0
}
