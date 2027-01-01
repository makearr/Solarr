// Package journal makes an import's placing survive a stop: each file is written down before it is placed, the unit's
// decision ends the lines, and what a stopped process leaves behind is taken back before anything is imported again, so
// the unit is placed from the start like one that was never interrupted.
package journal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// waitAtMost is how long a process waits for the disk or download folder of a file; after it the file stays where it is.
const waitAtMost = 24 * time.Hour

// ErrWaiting is an import whose files an earlier, interrupted one still holds on a disk that is not there now.
var ErrWaiting = errors.New("files of an interrupted import wait for their disk or download folder to be back")

// Root is a root folder as taking a file back needs it.
type Root struct {
	ID   int64
	Path string
}

// Config is what a Journal needs; Logger is optional.
type Config struct {
	FS       fsx.FS
	Placings library.Placings
	// Roots are the library's root folders, asked fresh.
	Roots func() []Root
	// Reachable says a root folder's disk is there: a file missing from one that is not says nothing.
	Reachable func(ctx context.Context, rootFolderID int64) bool
	Clock     clock.Clock
	Logger    *slog.Logger
}

// Journal journals the placing of every import of one process; nil journals nothing.
type Journal struct {
	config Config
	logger *slog.Logger

	// recovering keeps two callers from taking the same files back.
	recovering sync.Mutex

	mutex sync.Mutex
	live  map[string]bool
	// waiting is since when this process waits for a file, by destination; only Recover touches it.
	waiting map[string]time.Time
}

// New builds the process's journal: one for all its imports, or each would take back what another is placing.
func New(config Config) *Journal {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Journal{config: config, logger: logger, live: map[string]bool{}, waiting: map[string]time.Time{}}
}

// Run is one placing: the units one importer call is given.
type Run struct {
	journal *Journal
	key     string
}

// Begin starts a placing; what is placed and created under the answered context is journalled until End.
func (j *Journal) Begin(ctx context.Context) (context.Context, *Run, error) {
	if j == nil {
		return ctx, nil, nil
	}
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return ctx, nil, fmt.Errorf("journal: name the run: %w", err)
	}
	run := &Run{journal: j, key: hex.EncodeToString(random)}
	j.mutex.Lock()
	j.live[run.key] = true
	j.mutex.Unlock()
	return mover.WithJournal(library.WithPlacingRun(ctx, run.key), run), run, nil
}

// Recording is the context to record the run's decisions under; that write ends its lines.
func (r *Run) Recording(ctx context.Context) context.Context {
	if r == nil {
		return ctx
	}
	return library.RecordingPlacing(library.WithPlacingRun(ctx, r.key))
}

// End closes the run. What it placed without a recorded decision, because recording failed, is taken back now, or at the
// next start when the process is stopping. ctx is one the run does not journal.
func (r *Run) End(ctx context.Context) {
	if r == nil {
		return
	}
	r.journal.mutex.Lock()
	delete(r.journal.live, r.key)
	r.journal.mutex.Unlock()
	if ctx.Err() != nil {
		return
	}
	if err := r.journal.Recover(ctx); err != nil {
		r.journal.logger.Warn("unrecorded import not taken back yet", slog.Any("error", err))
	}
}

// Intend implements mover.Journal.
func (r *Run) Intend(ctx context.Context, sourceAbs, destAbs string, sizeBytes int64) error {
	hash, err := library.QuickHash(r.journal.config.FS, sourceAbs, sizeBytes)
	if err != nil {
		return err
	}
	file := library.PlacingFile{
		Run: r.key, SourcePath: sourceAbs, DestPath: destAbs, SizeBytes: sizeBytes, QuickHash: hash,
	}
	file.RootFolderID, file.RelPath = r.journal.locate(destAbs)
	return r.journal.config.Placings.Intend(ctx, file)
}

// Withdraw implements mover.Journal.
func (r *Run) Withdraw(ctx context.Context, destAbs string) error {
	return r.journal.config.Placings.Withdraw(ctx, r.key, destAbs)
}

// locate is the innermost root folder a path lies in, and the path below it.
func (j *Journal) locate(destAbs string) (rootFolderID int64, relPath string) {
	longest := 0
	for _, root := range j.config.Roots() {
		base := path.Clean(root.Path)
		if len(base) > longest && destAbs != base && fsx.Within(base, destAbs) {
			longest, rootFolderID, relPath = len(base), root.ID, strings.TrimPrefix(strings.TrimPrefix(destAbs, base), "/")
		}
	}
	return rootFolderID, relPath
}

// Ready takes back what stopped imports left, and refuses a source whose files still wait.
func (j *Journal) Ready(ctx context.Context, sourcePath string) error {
	if j == nil {
		return nil
	}
	if err := j.Recover(ctx); err != nil {
		if ctx.Err() != nil {
			return err
		}
		// Another source's trouble does not keep this one from being imported.
		j.logger.Warn("interrupted import not taken back yet", slog.Any("error", err))
	}
	files, _, err := j.left(ctx)
	if err != nil {
		return err
	}
	for _, file := range files {
		if fsx.Within(sourcePath, file.SourcePath) {
			return fmt.Errorf("%w: %s", ErrWaiting, file.DestPath)
		}
	}
	return nil
}

// left is what is journalled under runs no longer live.
func (j *Journal) left(ctx context.Context) ([]library.PlacingFile, []library.PlacingMade, error) {
	files, made, err := j.config.Placings.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	j.mutex.Lock()
	defer j.mutex.Unlock()
	leftFiles, leftMade := files[:0], made[:0]
	for _, file := range files {
		if !j.live[file.Run] {
			leftFiles = append(leftFiles, file)
		}
	}
	for _, one := range made {
		if !j.live[one.Run] {
			leftMade = append(leftMade, one)
		}
	}
	return leftFiles, leftMade, nil
}

// Recover takes back the files of every placing that ended without its decision recorded, and releases what was created
// for them. Every step can be repeated, so a stop during it is made good by the next call. A file whose disk is not
// there stays journalled.
func (j *Journal) Recover(ctx context.Context) error {
	if j == nil {
		return nil
	}
	j.recovering.Lock()
	defer j.recovering.Unlock()
	files, made, err := j.left(ctx)
	if err != nil || len(files)+len(made) == 0 {
		return err
	}
	waiting := map[string]bool{}
	var failures []error
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		settled, err := j.takeBack(ctx, file)
		if err != nil {
			failures = append(failures, err)
		}
		if !settled {
			waiting[file.Run] = true
		}
	}
	// A work goes first and takes its items and editions along: whoever else wants it is told by an item the run did not make.
	for _, kind := range []library.PlacingMadeKind{library.PlacingMadeWork, library.PlacingMadeItem, library.PlacingMadeEdition} {
		for _, one := range made {
			if one.Kind != kind || waiting[one.Run] {
				continue
			}
			if err := j.config.Placings.Release(ctx, one); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

// takeBack undoes one file and its catalogue row; false leaves it journalled for a later call.
func (j *Journal) takeBack(ctx context.Context, file library.PlacingFile) (settled bool, err error) {
	placings := j.config.Placings
	outcome, err := j.settle(ctx, file)
	if err != nil {
		return false, fmt.Errorf("journal: take back %s: %w", file.DestPath, err)
	}
	attributes := []any{slog.String("file", file.DestPath), slog.String("source", file.SourcePath)}
	switch outcome {
	case outcomeGone:
		if err := placings.TakenBack(ctx, file); err != nil {
			return false, err
		}
		j.logger.Info("interrupted import: file taken back", attributes...)
		return true, nil
	case outcomeWaits:
		since, known := j.waiting[file.DestPath]
		if !known {
			since = j.config.Clock.Now()
			j.waiting[file.DestPath] = since
		}
		if j.config.Clock.Since(since) < waitAtMost {
			j.logger.Warn("interrupted import: waiting for the disk or the download folder", attributes...)
			return false, nil
		}
		fallthrough
	default:
		j.logger.Warn("interrupted import: file left in the library", attributes...)
		return true, placings.Withdraw(ctx, file.Run, file.DestPath)
	}
}

type outcome int

const (
	// outcomeGone: the destination is free again and the source is where it was, or nobody has the file any more.
	outcomeGone outcome = iota
	// outcomeWaits: a folder is missing, so nothing can be told yet.
	outcomeWaits
	// outcomeKept: what lies at the destination is not provably this import's, or is the only copy and has no way back.
	outcomeKept
)

// settle brings one file's two paths back to what they were before the import. It removes the destination only while the
// source holds the same bytes, and moves it back only when it still is the file that was journalled.
func (j *Journal) settle(ctx context.Context, file library.PlacingFile) (outcome, error) {
	if file.RootFolderID != 0 && !j.config.Reachable(ctx, file.RootFolderID) {
		return outcomeWaits, nil
	}
	fsys := j.config.FS
	source, err := contentAt(fsys, file.SourcePath)
	if err != nil {
		return outcomeKept, err
	}
	placed, err := contentAt(fsys, file.DestPath)
	if err != nil {
		return outcomeKept, err
	}
	switch {
	case source.exists && placed.exists && leadsTo(fsys, file.SourcePath, file.DestPath):
		return outcomeKept, nil
	case source.exists && !placed.exists:
		return outcomeGone, nil
	case source.exists:
		if !placed.regular || source.size != placed.size || source.hash != placed.hash {
			return outcomeKept, nil
		}
		return outcomeGone, fsys.Remove(file.DestPath)
	}
	// A download folder that is gone may be one that is not mounted: moving into it would hide the file below the mount.
	if info, err := fsys.Stat(path.Dir(file.SourcePath)); errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir {
		return outcomeWaits, nil
	} else if err != nil {
		return outcomeKept, err
	}
	if !placed.exists {
		return outcomeGone, nil
	}
	if !placed.regular || placed.size != file.SizeBytes || placed.hash != file.QuickHash {
		return outcomeKept, nil
	}
	method, err := mover.PlaceOneOnDisk(ctx, fsys, file.DestPath, file.SourcePath, file.SizeBytes, []mover.PlaceMethod{mover.PlaceMove})
	if err == nil && method != mover.PlaceMove {
		err = fmt.Errorf("copied back to %s, but still in the library", file.SourcePath)
	}
	return outcomeGone, err
}

// leadsTo says the source is by now only a link to the placed file, as someone who keeps seeding a moved file leaves it.
func leadsTo(fsys fsx.FS, sourcePath, destPath string) bool {
	if placed, err := fsys.Lstat(destPath); err != nil || !placed.Mode.IsRegular() {
		return false
	}
	source, sourceErr := fsys.Resolve(sourcePath)
	dest, destErr := fsys.Resolve(destPath)
	return sourceErr == nil && destErr == nil && source == dest
}

// content is what lies at a path.
type content struct {
	exists  bool
	regular bool
	size    int64
	hash    string
}

// contentAt reads a path for comparison; a link counts as the file it leads to, one that leads nowhere as not regular.
func contentAt(fsys fsx.FS, absolute string) (content, error) {
	if _, err := fsys.Lstat(absolute); errors.Is(err, fs.ErrNotExist) {
		return content{}, nil
	} else if err != nil {
		return content{}, err
	}
	info, err := fsys.Stat(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return content{exists: true}, nil
	}
	if err != nil {
		return content{}, err
	}
	if !info.Mode.IsRegular() {
		return content{exists: true}, nil
	}
	hash, err := library.QuickHash(fsys, absolute, info.Size)
	if err != nil {
		return content{}, err
	}
	return content{exists: true, regular: true, size: info.Size, hash: hash}, nil
}
