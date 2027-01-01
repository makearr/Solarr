// Package importjob is ADR-48's import.inspect job: it walks a folder resumably, records each unit, refuses the ones
// an exclusion poisons, and hands the rest to their library's media type (importing/batch), which identifies, decides
// and places them. ManualCommitter is the Import screen's own actions on what the walk held or could not yet place.
package importjob

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/importing/pack"
	"github.com/makearr/Solarr/internal/importing/unpack"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/archive"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/events"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// JobType is the registered type of an import inspection run.
const JobType = jobs.Type("import.inspect")

// Definition declares how the job behaves: potentially long (a whole-library adoption) and
// resumable, in the import pool, whose one slot is ADR-3's fixed import concurrency. In
// maintenance a finished download waited behind every rescan (found 2026-09-28).
var Definition = jobs.Definition{
	Name: "Importing",
	Type: JobType, Pool: jobs.PoolImport, Mutating: true, MaxAttempts: 3,
}

// ActionKeyFor deduplicates concurrent submissions of the same source path.
// It does not by itself make a *retry* of one execution safe -- Job.Run's own
// resume-by-lookup does that (see resumeOrCreate).
func ActionKeyFor(sourcePath string) string {
	return fmt.Sprintf("%s:%s", JobType, sourcePath)
}

// ActionKeyOf keys a job by what it imports: a tracked download has its own key, so a watcher's import of the same
// folder cannot absorb it and strip the link to the download.
func ActionKeyOf(payload Payload) string {
	if payload.AcquisitionID != nil {
		return fmt.Sprintf("%s.acquisition:%d", JobType, *payload.AcquisitionID)
	}
	if payload.Use != nil {
		// Its own key: an absorbed request would lose the track the file is for.
		return fmt.Sprintf("%s:use:%s:%d.%d", ActionKeyFor(payload.SourcePath), payload.Use.ExternalID, payload.Use.Disc, payload.Use.Track)
	}
	if payload.Preview {
		// A preview never absorbs a real import of the folder, and the other way round.
		return ActionKeyFor(payload.SourcePath) + ":preview"
	}
	return ActionKeyFor(payload.SourcePath)
}

// Payload is what an import job carries.
type Payload struct {
	// SourcePath is the folder to import, or one loose file.
	SourcePath    string `json:"source_path"`
	Origin        string `json:"origin"`
	CategoryID    *int64 `json:"category_id,omitempty"`
	AcquisitionID *int64 `json:"acquisition_id,omitempty"`
	// ItemID names the desired item of files brought for it without a download; see batch.Request.
	ItemID *int64 `json:"item_id,omitempty"`
	// Preview holds every unit for review instead of placing the confident
	// ones (Lidarr's interactive import, revision.md 7.9).
	Preview bool `json:"preview,omitempty"`
	// TransferLadder is a download folder's own order; empty keeps the Import screen's.
	TransferLadder []string `json:"transfer_ladder,omitempty"`
	// Only limits the import to these files, relative to the source's folder: the finished ones of a download that stalled.
	Only []string `json:"only,omitempty"`
	// BestMatch routes each unit of a session without a library to the library that fits it, instead of holding it.
	BestMatch bool `json:"best_match,omitempty"`
	// AddUnknown overrides the Add unknown items setting for what a watched folder or a client's download brings; nil follows it.
	AddUnknown *bool `json:"add_unknown,omitempty"`
	// Monitor is what an item added by such an import is monitored for, a batch.Monitor value; "" is none.
	Monitor string `json:"monitor,omitempty"`
	// Use places the one file of the source on a named track once it has been inspected.
	Use *UseFile `json:"use,omitempty"`

	// skip and unopened are set by Run for the source's own walk beside its archives; never queued.
	skip     map[string]bool
	unopened []unpack.Failure
}

// Policy is what this job needs from settings.db, asked fresh per run; no internal/db/settings import (architecture section 2), cmd/solarr/adapters bridges it.
type Policy interface {
	ImportAutoCommitConfidence() float64
	// ImportAddUnknown says whether an automatic import may add an item no library tracks yet.
	ImportAddUnknown() bool
	// RefusedByExclusion reports the ADR-53 refuse-action pattern matching name (todo 4.15); ignore-action matches are not surfaced because CLASSIFY already treats them as junk.
	RefusedByExclusion(name, mediaType string, categoryID *int64) (pattern string, found bool)
}

// Job runs one import.inspect execution: walk, identify, shape, decide, record.
type Job struct {
	quality        func(ctx context.Context, acquisitionID, categoryID int64, path string) int64
	target         func(ctx context.Context, acquisitionID int64) *importbatch.Target
	tracked        func(ctx context.Context, sourcePath string) (int64, bool)
	workspace      string
	recycleArchive func(ctx context.Context, categoryID *int64, sourcePath, file string) error
	archiveLimits  archive.Limits
	maxArchive     func() int64
	fsys           fsx.FS
	sessions       library.ImportSessions
	policy         Policy
	// packs is todo 4.11's own detection sink: detection needs no category, so it runs whether or not anything was placed.
	packs library.Packs
	// importers identify and place a batch, by media type; unassigned names the one a session without a library uses.
	importers   map[string]importbatch.Importer
	mediaTypeOf func(categoryID int64) string
	unassigned  string
	// libraries are the ones a Best match import may route to, asked fresh per cluster.
	libraries func() []Library
	// rules answers the library of a media type that the facts' rules name, 0 for none.
	rules func(ctx context.Context, mediaType string, facts importbatch.Facts) (int64, error)
	// events is optional: nil means no progress is published.
	events *events.Bus
	// onCommitted is optional: told when a finished session placed anything, so new editions enrich now.
	onCommitted func(context.Context)
	clock       clock.Clock
	logger      *slog.Logger
	// releases keeps what a grabbed release said with the files it brought; records nothing without Config.Acquisitions.
	releases releaseNotes
	// provisional holds, per running session, the units the listing pass recorded that the identifying pass has not replaced yet.
	provisionalMu sync.Mutex
	provisional   map[int64]map[string][]int64
	// nameMatches holds, per running session and unit (nameKey), what the name stage matched, for the identifying pass to confirm.
	nameMatches map[int64]map[string]importbatch.UnitMatch
	// workTitle shows a matched work by its title; nil shows none.
	workTitle  func(ctx context.Context, workID int64) (string, error)
	placeUse   func(ctx context.Context, sessionID int64, use UseFile) error
	journal    *journal.Journal
	partFilled func(ctx context.Context, workID, partID int64) (bool, error)
}

// Config is what a Job needs. Every field is required except MediaTypeOf, Libraries, Workspace, ArchiveLimits, Events,
// OnCommitted and Logger.
type Config struct {
	FS       fsx.FS
	Sessions library.ImportSessions
	Policy   Policy
	Packs    library.Packs
	// Importers identify and place a batch by media type; MediaTypeOf names a library's type. Unassigned is the type
	// whose importer takes a session with no library yet, identifying without placing.
	Importers   map[string]importbatch.Importer
	MediaTypeOf func(categoryID int64) string
	Unassigned  string
	// Libraries are the ones a Best match import may route a unit to; nil routes none, so every unit is skipped.
	Libraries func() []Library
	// Rules routes an identified unit of a Best match import by the libraries' rules; nil routes by media type only.
	Rules func(ctx context.Context, mediaType string, facts importbatch.Facts) (int64, error)
	// Tracked answers the download a folder belongs to while that download is still being followed; the folder watcher
	// leaves such a folder to the download's own import. Nil tracks nothing.
	Tracked func(ctx context.Context, sourcePath string) (acquisitionID int64, tracked bool)
	// Quality is optional: what a download's file is judged as before it is placed, for whoever tells of the import.
	Quality func(ctx context.Context, acquisitionID, categoryID int64, path string) int64
	// Target is optional: what a download was grabbed for, nil where a unit's work cannot be compared with it.
	Target func(ctx context.Context, acquisitionID int64) *importbatch.Target
	// Acquisitions finds the download a session came in, whose release name is kept with the files; nil keeps none.
	Acquisitions importbatch.AcquisitionSource
	// RecycleArchive moves one archive file of an imported source to the recycle bin; nil keeps the archives in place.
	RecycleArchive func(ctx context.Context, categoryID *int64, sourcePath, file string) error
	// Workspace is where archives are opened (outside every library root); empty leaves archives unopened.
	Workspace string
	// ArchiveLimits bounds an expansion; zero is archive.DefaultLimits.
	ArchiveLimits archive.Limits
	// MaxArchiveBytes reads the administrator's largest archive each time one is opened; nil keeps the limits' own.
	MaxArchiveBytes func() int64
	// WorkTitle names a work for the name stage's provisional match; nil shows the match without a title.
	WorkTitle   func(ctx context.Context, workID int64) (string, error)
	Events      *events.Bus
	OnCommitted func(context.Context)
	// PlaceUse places a session's one file on the track its payload names; nil refuses such a payload.
	PlaceUse func(ctx context.Context, sessionID int64, use UseFile) error
	// PartFilled says a part has a file; nil leaves it to the placing.
	PartFilled func(ctx context.Context, workID, partID int64) (bool, error)
	// Journal takes back what a stopped import placed; the process's one, shared with the ManualCommitter. Nil journals nothing.
	Journal *journal.Journal
	Clock   clock.Clock
	Logger  *slog.Logger
}

// NewJob builds the handler.
func NewJob(config Config) *Job {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Job{
		fsys: config.FS, sessions: config.Sessions, policy: config.Policy, packs: config.Packs,
		workspace: config.Workspace, recycleArchive: config.RecycleArchive, archiveLimits: config.ArchiveLimits, maxArchive: config.MaxArchiveBytes,
		importers: config.Importers, mediaTypeOf: config.MediaTypeOf, unassigned: config.Unassigned, libraries: config.Libraries,
		rules: config.Rules, tracked: config.Tracked, events: config.Events, onCommitted: config.OnCommitted, clock: config.Clock, logger: logger,
		placeUse: config.PlaceUse, journal: config.Journal, partFilled: config.PartFilled,
		releases: releaseNotes{acquisitions: config.Acquisitions, clock: config.Clock}, workTitle: config.WorkTitle, quality: config.Quality, target: config.Target,
	}
}

// errCancelled stops Walk once RequestCancel marks the session; Run turns it
// into an ImportCancelled finish, never the executor's retryable failure.
var errCancelled = errors.New("importjob: session cancelled")

// Run walks payload.SourcePath, identifying and recording each unit; a retry resumes since resumeOrCreate finds the session already in progress for this source path.
func (j *Job) Run(ctx context.Context, job jobs.Job) error {
	var payload Payload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Terminalf("importjob.payload", string(job.Type), err)
	}
	if (payload.Origin == library.ImportOriginWatched || payload.Origin == library.ImportOriginClient) && j.tracked != nil {
		if id, tracked := j.tracked(ctx, payload.SourcePath); tracked {
			j.logger.Info("watched folder left to its tracked download",
				slog.String("source_path", payload.SourcePath), slog.Int64("acquisition_id", id))
			return nil
		}
	}
	// Each instance keeps its own versions: a file from a peer never replaces one owned here.
	if payload.Origin == library.ImportOriginPeer {
		ctx = model.KeepOwned(ctx)
	}
	// An archive is a folder (ADR-49): its contents are opened into a workspace and imported as one, then the
	// source's own loose files, if it has any.
	// A download's finished files are imported as they are: its other archive parts are missing or half written.
	if len(payload.Only) > 0 {
		return j.runSession(ctx, job, payload)
	}
	// Before the source is read: files of a stopped import belong in it.
	waiting := j.journal.Ready(ctx, payload.SourcePath)
	opened := j.unpack(ctx, payload)
	if opened.contents {
		inner := payload
		inner.SourcePath = opened.workspace
		if err := j.runSession(ctx, job, inner); err != nil {
			return err
		}
		// Units held for review still read their files from the workspace; the weekly sweep clears it later.
		if !j.holdsQueuedUnits(ctx, opened.workspace) {
			if _, err := fsx.RemoveTree(j.fsys, opened.workspace); err != nil {
				j.logger.Warn("import workspace not removed", slog.String("workspace", opened.workspace), slog.Any("error", err))
			} else if payload.Origin == library.ImportOriginManual && !payload.Preview && j.placedAll(ctx, opened.workspace) {
				j.recycleSourceFiles(ctx, payload.SourcePath, payload.CategoryID, opened.archives, "archives")
				j.recycleSourceFiles(ctx, payload.SourcePath, payload.CategoryID, opened.pages, "page images")
			}
		}
	}
	if opened.handled {
		if waiting == nil && len(opened.failed) == 0 && !j.hasLooseMedia(ctx, payload, opened.skip) {
			return nil
		}
		payload.skip, payload.unopened = opened.skip, opened.failed
	}
	return j.runSession(ctx, job, payload)
}

// holdsQueuedUnits reports whether the newest finished session of a source still has units waiting for a person.
func (j *Job) holdsQueuedUnits(ctx context.Context, sourcePath string) bool {
	sessions, err := j.sessions.ListBySourcePath(ctx, sourcePath, library.ImportDone)
	if err != nil {
		return true
	}
	for _, session := range sessions {
		units, err := j.sessions.ListUnits(ctx, session.ID)
		if err != nil {
			return true
		}
		for _, unit := range units {
			if unit.Decision == library.UnitQueue && unit.WorkID == nil {
				return true
			}
		}
	}
	return false
}

// placedAll reports whether the newest finished session of a source placed every unit it held.
func (j *Job) placedAll(ctx context.Context, sourcePath string) bool {
	sessions, err := j.sessions.ListBySourcePath(ctx, sourcePath, library.ImportDone)
	if err != nil || len(sessions) == 0 {
		return false
	}
	units, err := j.sessions.ListUnits(ctx, sessions[0].ID)
	if err != nil || len(units) == 0 {
		return false
	}
	for _, unit := range units {
		if unit.WorkID == nil {
			return false
		}
	}
	return true
}

// recycleSourceFiles sends files of an imported source to the recycle bin; one that cannot move, as on a read-only
// download mount, stays.
func (j *Job) recycleSourceFiles(ctx context.Context, sourcePath string, categoryID *int64, files []string, what string) {
	if j.recycleArchive == nil || len(files) == 0 {
		return
	}
	recycled := 0
	for _, file := range files {
		if err := j.recycleArchive(ctx, categoryID, sourcePath, file); err != nil {
			j.logger.Info("source file kept in place", slog.String("file", file), slog.Any("error", err))
			continue
		}
		recycled++
	}
	j.logger.Info("source "+what+" recycled", slog.String("source_path", sourcePath), slog.Int("files", recycled))
}

// workspaceLifetime is how long a workspace kept for a review waits before it is swept.
const workspaceLifetime = 7 * 24 * time.Hour

// sweepWorkspaces removes the workspaces older than workspaceLifetime.
func (j *Job) sweepWorkspaces() {
	if _, err := unpack.SweepOlderThan(j.fsys, j.workspace, j.clock.Now().Add(-workspaceLifetime)); err != nil {
		j.logger.Warn("old import workspaces not removed", slog.String("workspace", j.workspace), slog.Any("error", err))
	}
}

// opening is what unpack made of a source's archives and folders of pages.
type opening struct {
	workspace string
	// handled says archives or folders of pages were taken up, and the source's own walk leaves them out (skip).
	handled bool
	// contents says the workspace holds something to import.
	contents bool
	// archives and pages are the source files to retire once all of the workspace is placed.
	archives, pages []string
	skip            map[string]bool
	failed          []unpack.Failure
}

// unpack opens the source's archives into a workspace of its own and has the library's type pack its folders of loose
// pages there; nothing written, or a failure, leaves the source to be imported as it is. A workspace is never itself
// unpacked again.
func (j *Job) unpack(ctx context.Context, payload Payload) opening {
	sourcePath := payload.SourcePath
	if j.workspace == "" || fsx.Within(j.workspace, sourcePath) {
		return opening{}
	}
	j.sweepWorkspaces()
	sum := sha256.Sum256([]byte(sourcePath))
	// Named after the source so a workspace session reads as what it came from, and the hash keeps two sources apart.
	workspace := path.Join(j.workspace, fsx.SanitiseComponent(path.Base(sourcePath))+"-"+hex.EncodeToString(sum[:])[:8])
	if j.holdsQueuedUnits(ctx, workspace) {
		// Held units still read their files from here: opening the archives again would wipe them.
		j.logger.Info("source waits for its held units; archives not opened again", slog.String("source_path", sourcePath))
		return opening{}
	}
	if _, err := fsx.RemoveTree(j.fsys, workspace); err != nil {
		j.logger.Warn("import workspace not cleared", slog.String("workspace", workspace), slog.Any("error", err))
		return opening{}
	}
	expanded, err := unpack.Expand(ctx, j.fsys, sourcePath, workspace, j.limits())
	if err != nil {
		j.logger.Warn("archives could not be opened", slog.String("source_path", sourcePath), slog.Any("error", err))
		_, _ = fsx.RemoveTree(j.fsys, workspace)
		return opening{}
	}
	for _, failure := range expanded.Failed {
		j.logger.Warn("archive could not be opened", slog.String("source_path", sourcePath),
			slog.String("archive", failure.Archive), slog.Any("error", failure.Err))
	}
	if expanded.Opened > 0 {
		j.logger.Info("archives opened for import", slog.String("source_path", sourcePath), slog.Int("archives", expanded.Opened))
		j.dropDuplicates(ctx, payload, expanded)
	}
	packed, pages := j.packFolders(ctx, payload, workspace, expanded.Opened > 0)
	result := opening{
		workspace: workspace, handled: len(expanded.Volumes) > 0 || packed > 0,
		archives: expanded.Complete, pages: pages, failed: expanded.Failed, skip: map[string]bool{},
	}
	entries, err := j.fsys.ReadDir(workspace)
	result.contents = err == nil && len(entries) > 0
	for _, volume := range expanded.Volumes {
		result.skip[volume] = true
	}
	root, _ := unitsRoot(j.fsys, sourcePath)
	for _, page := range pages {
		result.skip[strings.TrimPrefix(page, root+"/")] = true
	}
	return result
}

// dropDuplicates leaves out of the workspace what the source also holds loose; a failure only imports such a file twice.
func (j *Job) dropDuplicates(ctx context.Context, payload Payload, expanded unpack.Result) {
	if _, own := unitsRoot(j.fsys, payload.SourcePath); own != nil {
		return
	}
	books := j.walkOptions(payload.SourcePath, payload).Books
	dropped, err := unpack.DropDuplicates(ctx, j.fsys, payload.SourcePath, expanded.Volumes, expanded.Folders,
		func(relPath string) bool { return countsAsMedia(relPath, books) })
	if err != nil {
		j.logger.Warn("archive contents not compared with the loose files",
			slog.String("source_path", payload.SourcePath), slog.Any("error", err))
	}
	if dropped > 0 {
		j.logger.Info("files already loose left in their archives",
			slog.String("source_path", payload.SourcePath), slog.Int("files", dropped))
	}
}

// packFolders has the library's type pack folders of loose pages, from the source and from the archives just opened,
// into the workspace. Only an import into a library whose type packs does: a Best match would turn a music
// download's scans into a comic.
func (j *Job) packFolders(ctx context.Context, payload Payload, workspace string, archivesOpened bool) (packed int, pages []string) {
	if _, loose := unitsRoot(j.fsys, payload.SourcePath); payload.CategoryID == nil || loose != nil {
		return 0, nil
	}
	importer, _ := j.importerFor(payload.CategoryID)
	packer, ok := importer.(importbatch.FolderPacker)
	if !ok {
		return 0, nil
	}
	fromSource, err := packer.PackFolders(ctx, payload.SourcePath, workspace)
	if err != nil {
		j.logger.Warn("folders of pages not packed", slog.String("source_path", payload.SourcePath), slog.Any("error", err))
	}
	for _, folder := range fromSource {
		pages = append(pages, folder.Pages...)
	}
	packed = len(fromSource)
	if archivesOpened {
		fromArchives, err := packer.PackFolders(ctx, workspace, workspace)
		if err != nil {
			j.logger.Warn("folders of pages not packed", slog.String("source_path", workspace), slog.Any("error", err))
		}
		packed += len(fromArchives)
	}
	if packed > 0 {
		j.logger.Info("folders of pages packed for import", slog.String("source_path", payload.SourcePath), slog.Int("files", packed))
	}
	return packed, pages
}

func (j *Job) limits() archive.Limits {
	limits := j.archiveLimits
	if limits == (archive.Limits{}) {
		limits = archive.DefaultLimits()
	}
	if j.maxArchive != nil {
		limits.MaxTotalBytes = j.maxArchive()
	}
	return limits
}

// hasLooseMedia reports whether the source holds media of its own, beside what was taken up into the workspace.
func (j *Job) hasLooseMedia(ctx context.Context, payload Payload, skip map[string]bool) bool {
	root, own := unitsRoot(j.fsys, payload.SourcePath)
	if own != nil {
		return slices.ContainsFunc(own, func(name string) bool { return !skip[name] && isMedia(name) })
	}
	files, err := inspect.ListFiles(ctx, j.fsys, root, 0)
	if err != nil {
		return true
	}
	books := j.walkOptions(root, payload).Books
	return slices.ContainsFunc(files, func(file inspect.File) bool {
		return !skip[file.RelPath] && countsAsMedia(file.RelPath, books)
	})
}

// countsAsMedia says a walk would take the file as media by its name; ebooks and comics only for a book library.
func countsAsMedia(relPath string, books bool) bool {
	return inspect.ClassOfName(relPath) == inspect.ClassMedia && (books || filekind.Of(relPath) != filekind.Book)
}

// runSession imports one source folder as one session.
func (j *Job) runSession(ctx context.Context, job jobs.Job, payload Payload) error {
	sessionID, cursor, done, threshold, cancelling, err := j.resumeOrCreate(ctx, &payload)
	if err != nil {
		return err
	}
	if cancelling {
		// Caught mid-cancel by a crash or retry -- honour it now rather than
		// silently starting a duplicate session over the same path.
		j.publishProgress(ctx, sessionID, importPhaseCancelled, "")
		return j.sessions.Finish(ctx, sessionID, library.ImportCancelled, j.clock.Now().Unix(), "")
	}
	if err := j.journal.Ready(ctx, payload.SourcePath); err != nil {
		return j.failSessionIfFinal(ctx, job, sessionID, err)
	}
	root, own := unitsRoot(j.fsys, payload.SourcePath)
	if own != nil {
		payload.Only = own
	}
	j.estimateOnce(ctx, sessionID, root, payload.Only)
	j.publishProgress(ctx, sessionID, importPhaseWalking, "")
	j.reportProgress(ctx, sessionID, job.Progress)

	if cursor == "" && len(done) == 0 {
		j.listFirst(ctx, sessionID, root, payload)
		defer j.dropProvisional(sessionID)
	}
	var result inspect.WalkResult
	if cursor != walkFinished {
		result, err = inspect.NewWalker().Walk(ctx, j.fsys, root, inspect.WalkState{Cursor: cursor},
			j.walkOptions(root, payload),
			func(ctx context.Context, batch []inspect.Unit) error {
				if payload.BestMatch && payload.CategoryID == nil {
					batch = j.splitByFit(j.routableLibraries(), root, batch)
				}
				batch, err := j.undecided(ctx, done, batch)
				if err != nil || len(batch) == 0 {
					return err
				}
				err = j.commitCluster(ctx, sessionID, root, own != nil, payload.ItemID, threshold, payload.Preview,
					payload.BestMatch, payload.TransferLadder, j.unknownFor(payload), batch)
				j.reportProgress(ctx, sessionID, job.Progress)
				return err
			})
	}
	if errors.Is(err, errCancelled) {
		j.logger.Info("import inspection cancelled",
			slog.Int64("session_id", sessionID), slog.String("source_path", payload.SourcePath))
		j.publishProgress(ctx, sessionID, importPhaseCancelled, "")
		return j.sessions.Finish(ctx, sessionID, library.ImportCancelled, j.clock.Now().Unix(), "")
	}
	if err != nil {
		return j.failSessionIfFinal(ctx, job, sessionID, err)
	}
	j.logger.Info("import inspection finished",
		slog.Int64("session_id", sessionID), slog.String("source_path", payload.SourcePath),
		slog.Int("units_emitted", result.UnitsEmitted), slog.Bool("completed", result.Completed))

	j.detectPacks(ctx, sessionID, payload.SourcePath, payload.Origin)
	if err := j.recordUnopened(ctx, sessionID, payload.unopened); err != nil {
		return err
	}

	if err := j.sessions.Finish(ctx, sessionID, library.ImportDone, j.clock.Now().Unix(), ""); err != nil {
		return err
	}
	j.publishProgress(ctx, sessionID, importPhaseDone, "")
	j.notifyCommitted(ctx, sessionID)
	if payload.Use != nil {
		return j.use(ctx, job, sessionID, *payload.Use)
	}
	return nil
}

// recordUnopened gives each archive that could not be opened a skipped unit saying why.
func (j *Job) recordUnopened(ctx context.Context, sessionID int64, failed []unpack.Failure) error {
	if len(failed) == 0 {
		return nil
	}
	evidence, err := json.Marshal(inspect.Evidence{})
	if err != nil {
		return err
	}
	units := make([]library.NewUnit, len(failed))
	for i, failure := range failed {
		units[i] = library.NewUnit{
			RelPath: failure.Archive, Shape: string(inspect.ShapeOf(inspect.Unit{})), FileCount: 1, Bytes: failure.Bytes,
			EvidenceJSON: string(evidence), Reason: model.ReasonIdentifying,
		}
	}
	ids, err := j.sessions.AddUnits(ctx, sessionID, units)
	if err != nil {
		return fmt.Errorf("importjob: add units for unreadable archives: %w", err)
	}
	decisions := make([]library.UnitDecision, len(failed))
	for i, failure := range failed {
		decisions[i] = library.UnitDecision{
			UnitID: ids[i], Decision: library.UnitSkip, Reason: model.ReasonArchiveUnreadable + ": " + failure.Err.Error(),
		}
	}
	return j.sessions.SetUnitDecisions(ctx, sessionID, decisions)
}

// use places the chosen file; a refusal leaves it held in its session, with the job failed to say why.
func (j *Job) use(ctx context.Context, job jobs.Job, sessionID int64, use UseFile) error {
	if j.placeUse == nil {
		return jobs.Terminalf("importjob.use", string(job.Type), ErrHeldCommitNotBuilt)
	}
	if err := j.place(ctx, sessionID, use); err != nil {
		return jobs.Terminalf("importjob.use", string(job.Type), errors.Join(err, j.leaveOut(ctx, sessionID, err)))
	}
	j.notifyCommitted(ctx, sessionID)
	return nil
}

// place puts the chosen file on its track, unless a download filled it since the person looked.
func (j *Job) place(ctx context.Context, sessionID int64, use UseFile) error {
	if j.partFilled != nil {
		filled, err := j.partFilled(ctx, use.WorkID, use.PartID)
		if err != nil {
			return err
		}
		if filled {
			return errTrackFilled
		}
	}
	return j.placeUse(ctx, sessionID, use)
}

var errTrackFilled = errors.New("importjob: the track has a file already")

// leaveOut skips what was not placed: left queued, a commit from the Import page could move the person's own file.
func (j *Job) leaveOut(ctx context.Context, sessionID int64, cause error) error {
	units, err := j.sessions.ListUnits(ctx, sessionID)
	if err != nil {
		return err
	}
	reason := library.UnitReasonNotPlaced
	if errors.Is(cause, errTrackFilled) {
		reason = library.UnitReasonTrackFilled
	}
	var decisions []library.UnitDecision
	for _, unit := range units {
		if unit.Decision == library.UnitQueue {
			decisions = append(decisions, library.UnitDecision{
				UnitID: unit.ID, Decision: library.UnitSkip, Reason: reason, CandidatesJSON: unit.CandidatesJSON,
			})
		}
	}
	return j.sessions.SetUnitDecisions(ctx, sessionID, decisions)
}

// failSessionIfFinal closes the session as failed when the executor will not run this job again, so the Import page
// and the download's poll see the failure instead of an inspection that never ends.
func (j *Job) failSessionIfFinal(ctx context.Context, job jobs.Job, sessionID int64, cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	last := job.MaxAttempts > 0 && job.Attempts+1 >= job.MaxAttempts
	if !last && jobs.Classify(cause) == jobs.ClassRetryable {
		return cause
	}
	// The listed units stay, to carry the cause; the deferred cleanup would take them away.
	j.provisionalMu.Lock()
	delete(j.provisional, sessionID)
	j.provisionalMu.Unlock()
	if err := failUndecided(context.WithoutCancel(ctx), j.sessions, sessionID, cause.Error()); err != nil {
		j.logger.Warn("import units not marked as failed", slog.Int64("session_id", sessionID), slog.Any("error", err))
	}
	if err := j.sessions.Finish(context.WithoutCancel(ctx), sessionID, library.ImportFailed, j.clock.Now().Unix(), cause.Error()); err != nil {
		j.logger.Warn("import session not closed as failed", slog.Int64("session_id", sessionID), slog.Any("error", err))
	}
	j.publishProgress(context.WithoutCancel(ctx), sessionID, importPhaseFailed, "")
	return cause
}

func (j *Job) notifyCommitted(ctx context.Context, sessionID int64) {
	if j.onCommitted == nil {
		return
	}
	session, err := j.sessions.Get(ctx, sessionID)
	if err != nil {
		j.logger.Debug("could not read session after import", slog.Any("error", err))
		return
	}
	if session.UnitsCommitted+session.UnitsWaiting > 0 {
		j.onCommitted(ctx)
	}
}

// unknownFor is what the import does with untracked items. A person's import and Solarr's own download keep the
// library's monitoring; what arrives by itself follows the setting and is added unmonitored.
func (j *Job) unknownFor(payload Payload) importbatch.Unknown {
	if payload.Origin != library.ImportOriginWatched && payload.Origin != library.ImportOriginClient {
		return importbatch.Unknown{}
	}
	add := j.policy.ImportAddUnknown()
	if payload.AddUnknown != nil {
		add = *payload.AddUnknown
	}
	monitor := cmp.Or(payload.Monitor, importbatch.MonitorNone)
	if monitor == MonitorLibrary {
		monitor = ""
	}
	return importbatch.Unknown{Hold: !add, Monitor: monitor}
}

// MonitorLibrary is the Payload.Monitor that keeps the library's own monitoring choice.
const MonitorLibrary = "library"

// walkFinished is the resume cursor of a session whose last cluster, the source's own folder, was already recorded.
const walkFinished = "."

// resumeOrCreate finds a not-yet-finished session for this exact source path and resumes it with
// the threshold and preview it was started with (answered 2026-09-24), or starts a new one; one
// found CANCELLING is reported as such rather than resumed.
func (j *Job) resumeOrCreate(
	ctx context.Context, payload *Payload,
) (sessionID int64, cursor string, done map[string][]library.Unit, threshold float64, cancelling bool, err error) {
	for _, state := range []string{library.ImportInspecting, library.ImportCancelling} {
		// Dismissal is a display concern, so resume looks past it.
		existing, err := j.sessions.ListBySourcePath(ctx, payload.SourcePath, state)
		if err != nil {
			return 0, "", nil, 0, false, fmt.Errorf("importjob: list %s sessions: %w", state, err)
		}
		for _, session := range existing {
			if !sameAcquisition(session.AcquisitionID, payload.AcquisitionID) {
				// A re-grab lands in the same folder: resuming the old session would skip its units and keep its acquisition.
				finished := library.ImportFailed
				if state == library.ImportCancelling {
					finished = library.ImportCancelled
				}
				const superseded = "superseded by a newer import of the same folder"
				if err := failUndecided(ctx, j.sessions, session.ID, superseded); err != nil {
					return 0, "", nil, 0, false, err
				}
				if err := j.sessions.Finish(ctx, session.ID, finished, j.clock.Now().Unix(), superseded); err != nil {
					return 0, "", nil, 0, false, fmt.Errorf("importjob: close superseded session %d: %w", session.ID, err)
				}
				continue
			}
			if state == library.ImportCancelling {
				return session.ID, "", nil, session.Threshold, true, nil
			}
			cursor, done, err = j.resumePoint(ctx, session.ID)
			if err != nil {
				return 0, "", nil, 0, false, err
			}
			payload.Preview = session.Preview
			return session.ID, cursor, done, session.Threshold, false, nil
		}
	}

	threshold = j.policy.ImportAutoCommitConfidence()
	id, err := j.sessions.Create(ctx, library.NewSession{
		SourcePath: payload.SourcePath, Origin: payload.Origin,
		AcquisitionID: payload.AcquisitionID, CategoryID: payload.CategoryID,
		Threshold: threshold, StartedAt: j.clock.Now().Unix(), Preview: payload.Preview,
	})
	if err != nil {
		return 0, "", nil, 0, false, fmt.Errorf("importjob: create session: %w", err)
	}
	return id, "", nil, threshold, false, nil
}

// resumePoint forgets the units an earlier attempt recorded and never decided, and answers where the walk goes on:
// after the last folder all of whose units are decided. done are the decided units by folder, not to be recorded twice.
func (j *Job) resumePoint(ctx context.Context, sessionID int64) (cursor string, done map[string][]library.Unit, err error) {
	units, err := j.sessions.ListUnits(ctx, sessionID)
	if err != nil {
		return "", nil, fmt.Errorf("importjob: list units for session %d: %w", sessionID, err)
	}
	var undecided []int64
	partial := map[string]bool{}
	// An unreadable archive's line is written after the walk, and again by the attempt that gets there.
	unfinished := func(unit library.Unit) bool {
		return unit.Reason == model.ReasonIdentifying || strings.HasPrefix(unit.Reason, model.ReasonArchiveUnreadable)
	}
	for _, unit := range units {
		if unfinished(unit) {
			undecided = append(undecided, unit.ID)
			partial[unit.RelPath] = true
		}
	}
	done = map[string][]library.Unit{}
	for _, unit := range units {
		if unfinished(unit) {
			continue
		}
		done[unit.RelPath] = append(done[unit.RelPath], unit)
		if partial[unit.RelPath] {
			continue
		}
		if cursor = unit.RelPath; cursor == "" {
			// The source's own folder is the walk's last cluster, and its units are the ones with no path.
			cursor = walkFinished
		}
	}
	for chunk := range slices.Chunk(undecided, unitChunk) {
		if err := j.sessions.DeleteUnits(ctx, sessionID, chunk); err != nil {
			return "", nil, err
		}
	}
	return cursor, done, nil
}

// unitChunk bounds the units one write touches.
const unitChunk = 200

// undecided leaves out of a walked folder the units an earlier attempt already decided.
func (j *Job) undecided(ctx context.Context, done map[string][]library.Unit, batch []inspect.Unit) ([]inspect.Unit, error) {
	var out []inspect.Unit
	for _, unit := range batch {
		rows := done[unit.Directory]
		at := -1
		for index, row := range rows {
			media, err := j.sessions.ListUnitMedia(ctx, row.ID)
			if err != nil {
				return nil, err
			}
			// A unit that had its folder to itself keeps no file list.
			if len(media) == 0 || sameMedia(media, unitMedia(unit)) {
				at = index
				break
			}
		}
		if at < 0 {
			out = append(out, unit)
			continue
		}
		done[unit.Directory] = slices.Delete(rows, at, at+1)
	}
	return out, nil
}

func sameMedia(a, b []library.UnitMedia) bool {
	byPath := func(x, y library.UnitMedia) int { return strings.Compare(x.RelPath, y.RelPath) }
	a, b = slices.SortedFunc(slices.Values(a), byPath), slices.SortedFunc(slices.Values(b), byPath)
	return slices.Equal(a, b)
}

// failUndecided ends the units of a session that will not be inspected again, each with why.
func failUndecided(ctx context.Context, sessions library.ImportSessions, sessionID int64, cause string) error {
	units, err := sessions.ListUnits(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("importjob: list units for session %d: %w", sessionID, err)
	}
	var failed []library.UnitDecision
	for _, unit := range units {
		if unit.Reason != model.ReasonIdentifying {
			continue
		}
		failed = append(failed, library.UnitDecision{
			UnitID: unit.ID, Decision: library.UnitFailed, Confidence: unit.Confidence, CandidatesJSON: unit.CandidatesJSON,
			Reason: "the import could not finish: " + cause,
		})
	}
	for chunk := range slices.Chunk(failed, unitChunk) {
		if err := sessions.SetUnitDecisions(ctx, sessionID, chunk); err != nil {
			return fmt.Errorf("importjob: fail the units of session %d: %w", sessionID, err)
		}
	}
	return nil
}

// CloseOrphanedSessions finishes the sessions that are still walking or cancelling with no job left to carry them on
// (a crash on the last attempt, or an older build that never closed them); it returns how many it closed.
func CloseOrphanedSessions(
	ctx context.Context, sessions library.ImportSessions, hasActiveJob func(ctx context.Context, actionKey string) (bool, error), at time.Time,
) (int, error) {
	closed := 0
	for _, state := range []string{library.ImportInspecting, library.ImportCancelling} {
		stuck, err := sessions.List(ctx, state, true)
		if err != nil {
			return closed, fmt.Errorf("importjob: list %s sessions: %w", state, err)
		}
		for _, session := range stuck {
			active, err := hasActiveJob(ctx, ActionKeyOf(Payload{SourcePath: session.SourcePath, AcquisitionID: session.AcquisitionID, Preview: session.Preview}))
			if err != nil {
				return closed, err
			}
			if active {
				continue
			}
			finished, reason := library.ImportFailed, "the import was interrupted and not resumed"
			if state == library.ImportCancelling {
				finished, reason = library.ImportCancelled, ""
			}
			if state == library.ImportInspecting {
				if err := failUndecided(ctx, sessions, session.ID, reason); err != nil {
					return closed, err
				}
			}
			if err := sessions.Finish(ctx, session.ID, finished, at.Unix(), reason); err != nil {
				return closed, fmt.Errorf("importjob: close orphaned session %d: %w", session.ID, err)
			}
			closed++
		}
	}
	return closed, nil
}

func sameAcquisition(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// estimateOnce persists inspect.EstimateUnits the first time only; a failure is logged and ignored (a courtesy, as in publishProgress) because a wrong ETA is worse than none.
func (j *Job) estimateOnce(ctx context.Context, sessionID int64, root string, only []string) {
	session, err := j.sessions.Get(ctx, sessionID)
	if err != nil {
		j.logger.Warn("could not read session before estimating units", slog.Any("error", err))
		return
	}
	if session.UnitsEstimated != nil {
		return
	}
	estimate, err := inspect.EstimateUnits(ctx, j.fsys, root, onlyThese(only))
	if err != nil {
		j.logger.Warn("import unit estimate failed", slog.String("source_path", root), slog.Any("error", err))
		return
	}
	if err := j.sessions.SetUnitsEstimated(ctx, sessionID, int64(estimate)); err != nil {
		j.logger.Warn("could not record import unit estimate", slog.Any("error", err))
	}
}

// detectPacks persists todo 4.11's pack.Detect result after a clean walk (never a cancelled one); adoption sessions are skipped since an organised library's same-artist siblings are a catalogue, not ADR-50 packs, and a failure is logged and ignored.
func (j *Job) detectPacks(ctx context.Context, sessionID int64, sourcePath, origin string) {
	if origin == library.ImportOriginAdoption {
		return
	}
	units, err := j.sessions.ListUnits(ctx, sessionID)
	if err != nil {
		j.logger.Warn("could not list units for pack detection", slog.Int64("session_id", sessionID), slog.Any("error", err))
		return
	}
	candidates := make([]pack.Candidate, len(units))
	byID := make(map[int64]library.Unit, len(units))
	for i, unit := range units {
		candidates[i] = pack.Candidate{UnitID: unit.ID, RelPath: unit.RelPath}
		byID[unit.ID] = unit
	}

	for _, group := range pack.Detect(path.Base(sourcePath), candidates) {
		items := make([]library.NewPackItem, len(group.Members))
		for i, member := range group.Members {
			unit := byID[member.UnitID]
			items[i] = library.NewPackItem{
				WorkID: unit.WorkID, EditionID: unit.EditionID, ImportUnitID: unit.ID,
				State: packItemStateFor(unit),
			}
		}
		if _, err := j.packs.Create(ctx, group.Kind, group.DetectedFrom, group.Confidence, group.Title,
			sessionID, j.clock.Now().Unix(), items,
		); err != nil {
			j.logger.Warn("could not record detected pack",
				slog.String("title", group.Title), slog.Int("members", len(group.Members)), slog.Any("error", err))
		}
	}
}

// packItemStateFor maps a unit's decision onto pack_item's states; COMMIT with no work_id yet reads as QUEUED like a real QUEUE, and ManualCommitter's ResolveItem moves either to RESOLVED.
func packItemStateFor(unit library.Unit) string {
	switch {
	case unit.Decision == library.UnitCommit && unit.WorkID != nil:
		return library.PackItemResolved
	case unit.Decision == library.UnitCommit, unit.Decision == library.UnitQueue:
		return library.PackItemQueued
	case unit.Decision == library.UnitSkip:
		return library.PackItemSkipped
	default:
		return library.PackItemFailed
	}
}

// discStructureOf reports whether a unit is a Blu-ray or DVD folder, and which folders say so.
func discStructureOf(unit inspect.Unit) (string, bool) {
	for _, signal := range unit.Evidence.Signals {
		if signal.Kind == inspect.SignalDiscStructure {
			return signal.Detail, true
		}
	}
	return "", false
}

// poisonedByExclusion checks every file a unit carries, Media and Other alike (a ".exe" beside audio lands in
// Other), against ADR-53's refuse action; "" for a unit not poisoned.
func (j *Job) poisonedByExclusion(unit inspect.Unit, mediaType string, categoryID *int64) string {
	for _, files := range [][]inspect.File{unit.Media, unit.Other} {
		for _, f := range files {
			if pattern, found := j.policy.RefusedByExclusion(path.Base(f.RelPath), mediaType, categoryID); found {
				return fmt.Sprintf("%s: %q matched %s", model.ReasonBlockedPattern, pattern, f.RelPath)
			}
		}
	}
	return ""
}

// commitCluster records one walked cluster's units, refuses those carrying an excluded file, and hands the rest to
// their media type to identify, decide and place. The session's category is read here rather than taken from the
// payload: a library assigned while the session walks places every cluster after it.
func (j *Job) commitCluster(
	ctx context.Context, sessionID int64, root string, loose bool, itemID *int64, threshold float64, preview, bestMatch bool,
	ladder []string, unknown importbatch.Unknown, batch []inspect.Unit,
) error {
	session, err := j.sessions.Get(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("importjob: check session %d: %w", sessionID, err)
	}
	if session.State == library.ImportCancelling {
		return errCancelled
	}
	var routes []routed
	if bestMatch && session.CategoryID == nil {
		routes = j.routeByFit(j.routableLibraries(), batch)
	} else {
		routes = j.routeBySession(session.CategoryID, batch)
	}

	j.screenRoutes(ctx, root, session.CategoryID != nil, routes)

	for i := range routes {
		if routes[i].unit.Leftover != "" {
			routes[i].skip = routes[i].unit.Leftover
		}
	}
	sharing := map[string]int{}
	for _, route := range routes {
		sharing[route.unit.Directory]++
	}
	newUnits := make([]library.NewUnit, len(routes))
	for i, route := range routes {
		if route.importer == nil && route.skip == "" {
			return fmt.Errorf("importjob: %q libraries have no import", route.mediaType)
		}
		evidenceJSON, err := json.Marshal(route.unit.Evidence)
		if err != nil {
			return fmt.Errorf("importjob: encode evidence for %s: %w", route.unit.Directory, err)
		}
		var bytes int64
		for _, f := range route.unit.Media {
			bytes += f.SizeBytes
		}
		fileCount := int64(len(route.unit.Media))
		if route.unit.Leftover != "" {
			fileCount = int64(len(route.unit.Other))
		}
		newUnits[i] = library.NewUnit{
			RelPath: route.unit.Directory, Shape: string(inspect.ShapeOf(route.unit)),
			FileCount: fileCount, Bytes: bytes, EvidenceJSON: string(evidenceJSON), CategoryID: route.own,
			// Undecided until its decision is written: a retry inspects it again.
			Reason: model.ReasonIdentifying,
		}
		// Neither a shared folder nor a loose file's can be walked again to find the unit.
		if sharing[route.unit.Directory] > 1 || loose {
			newUnits[i].Media = unitMedia(route.unit)
		}
	}
	j.replaceProvisional(ctx, sessionID, routes)
	ids, err := j.sessions.AddUnits(ctx, sessionID, newUnits)
	if err != nil {
		return fmt.Errorf("importjob: add units: %w", err)
	}

	// A refused file poisons its whole unit however confidently it would have resolved, so it never reaches IDENTIFY.
	decisions := make([]library.UnitDecision, len(routes))
	var groups []importGroup
	for i, route := range routes {
		reason := route.skip
		if reason == "" {
			reason = j.poisonedByExclusion(route.unit, route.mediaType, route.category)
		}
		if reason != "" {
			decisions[i] = library.UnitDecision{UnitID: ids[i], Decision: library.UnitSkip, Reason: reason}
			continue
		}
		if route.hold != "" {
			decisions[i] = library.UnitDecision{UnitID: ids[i], Decision: library.UnitQueue, Reason: route.hold}
			continue
		}
		if detail, isDisc := discStructureOf(route.unit); isDisc {
			decisions[i] = library.UnitDecision{
				UnitID: ids[i], Decision: library.UnitQueue,
				Reason: model.ReasonDiscStructure + ": disc structure (" + detail + ") is held for review, never placed automatically",
			}
			continue
		}
		groups = addToGroup(groups, route, i)
	}
	// What needs no importer is recorded at once; each group is recorded the moment its files are placed, so a later
	// group failing cannot make the session forget a unit that is already in the library.
	var skipped []library.UnitDecision
	for _, decision := range decisions {
		if decision.UnitID != 0 {
			skipped = append(skipped, decision)
		}
	}
	if err := j.sessions.SetUnitDecisions(ctx, sessionID, skipped); err != nil {
		return fmt.Errorf("importjob: record decisions: %w", err)
	}
	commit := func(group importGroup) error {
		request := importbatch.Request{
			SessionID: sessionID, AcquisitionID: session.AcquisitionID, SourcePath: root, Loose: loose || itemID != nil, ItemID: itemID,
			Preview: preview, Ladder: ladder, Threshold: threshold, ReleaseTitle: j.releases.titleOf(ctx, session.AcquisitionID),
			Unknown: unknown,
		}
		if group.category != nil {
			request.CategoryID = *group.category
		}
		for _, i := range group.members {
			request.Units = append(request.Units, routes[i].unit)
			request.UnitIDs = append(request.UnitIDs, ids[i])
		}
		if itemID == nil {
			request.Names = j.namesOf(sessionID, request.Units)
		}
		if j.target != nil && session.AcquisitionID != nil {
			request.Target = j.target(ctx, *session.AcquisitionID)
		}
		if bestMatch && session.CategoryID == nil {
			request.Route = j.routeByRules(group.mediaType, request.CategoryID)
		}
		// A clear lead is final only after the other types were asked (settleHeld).
		request.DeferLead = slices.ContainsFunc(j.routableLibraries(), func(library Library) bool { return library.MediaType != group.mediaType })
		placing, heard := importbatch.Listen(j.judged(ctx, request))
		placing, run, err := j.journal.Begin(placing)
		if err != nil {
			return err
		}
		defer run.End(ctx)
		result, err := group.importer.ImportBatch(placing, request)
		if err != nil {
			return fmt.Errorf("importjob: import batch: %w", err)
		}
		// Files brought for a known item are not offered to other types.
		if itemID == nil {
			j.settleHeld(placing, request, group, ids, &result, bestMatch && session.CategoryID == nil)
		}
		groupDecisions := make([]library.UnitDecision, len(group.members))
		for k := range group.members {
			groupDecisions[k] = result.Decisions[k]
			// Without a library nothing is placed, whatever the type's lookup says of its files.
			if request.CategoryID == 0 && groupDecisions[k].Decision == library.UnitQueue && groupDecisions[k].Reason != importbatch.ReasonPreview {
				groupDecisions[k].Reason = importbatch.ReasonNoLibrary
			}
			// Files brought for a known item are placed by hand, not matched again.
			if itemID == nil && request.CategoryID != 0 {
				explain(heard, request.Units[k], &groupDecisions[k])
			}
		}
		origin := j.releases.originOf(ctx, group.importer, session.AcquisitionID, nameOfSource(session.SourcePath, loose))
		for k := range group.members {
			if result.Placements[k] == nil {
				continue
			}
			placed := *result.Placements[k]
			placed.Release = origin
			groupDecisions[k].Placed = &placed
		}
		// A placement that is not recorded is a unit in the library the session cannot revert: not a thing to log and go on.
		if err := j.sessions.SetUnitDecisions(run.Recording(ctx), sessionID, groupDecisions); err != nil {
			return fmt.Errorf("importjob: record decisions: %w", err)
		}
		return nil
	}
	for _, group := range groups {
		if err := commit(group); err != nil {
			return err
		}
	}
	j.publishProgress(ctx, sessionID, importPhaseWalking, batch[len(batch)-1].Directory)
	return nil
}

// secondOpinionFloor is what another type must be sure of to take a weakly held unit: the threshold, which the incumbent
// is below (so a tie keeps it), and strictly more than a loose match (never a switch on a loose fit).
func secondOpinionFloor(threshold float64) float64 {
	return max(threshold, math.Nextafter(model.FolderLooseMatch, math.Inf(1)))
}

// secondOpinionTakes says another type's answer takes the unit: what it placed is always recorded (it was asked at floor),
// else it must have resolved a work at least that sure.
func secondOpinionTakes(named library.UnitDecision, placed *library.Placement, floor float64) bool {
	if placed != nil {
		return true
	}
	return (named.Decision == library.UnitCommit || named.WorkID != nil) && named.Confidence >= floor
}

// judged is ctx carrying the quality of a download's largest file, taken while it is still where the client left it.
func (j *Job) judged(ctx context.Context, request importbatch.Request) context.Context {
	if j.quality == nil || request.Preview || request.AcquisitionID == nil || request.CategoryID == 0 {
		return ctx
	}
	var largest inspect.File
	for _, unit := range request.Units {
		for _, file := range unit.Media {
			if file.SizeBytes > largest.SizeBytes {
				largest = file
			}
		}
	}
	if largest.RelPath == "" {
		return ctx
	}
	return model.WithQualityProfile(ctx, j.quality(ctx, *request.AcquisitionID, request.CategoryID, filepath.Join(request.SourcePath, largest.RelPath)))
}

// unitMedia are a unit's media files with paths relative to its own folder.
func unitMedia(unit inspect.Unit) []library.UnitMedia {
	files := make([]library.UnitMedia, len(unit.Media))
	for i, file := range unit.Media {
		files[i] = library.UnitMedia{RelPath: strings.TrimPrefix(strings.TrimPrefix(file.RelPath, unit.Directory), "/"), SizeBytes: file.SizeBytes}
	}
	return files
}

// importGroup is the units of a cluster one importer places into one library, as positions in the cluster.
type importGroup struct {
	mediaType string
	importer  importbatch.Importer
	category  *int64
	members   []int
}

// addToGroup puts a unit into the group of its type and library, in the order the groups first appear.
func addToGroup(groups []importGroup, route routed, position int) []importGroup {
	for k := range groups {
		if groups[k].mediaType == route.mediaType && sameCategory(groups[k].category, route.category) {
			groups[k].members = append(groups[k].members, position)
			return groups
		}
	}
	return append(groups, importGroup{mediaType: route.mediaType, importer: route.importer, category: route.category, members: []int{position}})
}

func sameCategory(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// routableLibraries are the libraries a Best match import may route to now.
func (j *Job) routableLibraries() []Library {
	if j.libraries == nil {
		return nil
	}
	return j.libraries()
}

// Import progress phases (todo 4.21's own SSE shape).
const (
	importPhaseWalking   = "walking"
	importPhaseDone      = "done"
	importPhaseCancelled = "cancelled"
	importPhaseFailed    = "failed"
)

// ImportProgress is one session's live update, published on topic "job",
// entity "import_session:<id>" -- phase, the per-decision breakdown and the unit last processed.
type ImportProgress struct {
	SessionID      int64  `json:"session_id"`
	Phase          string `json:"phase"`
	CurrentUnit    string `json:"current_unit,omitempty"`
	UnitsTotal     int64  `json:"units_total"`
	UnitsCommitted int64  `json:"units_committed"`
	UnitsWaiting   int64  `json:"units_waiting"`
	UnitsQueued    int64  `json:"units_queued"`
	// UnitsIdentifying are found and not decided yet, counted nowhere else.
	UnitsIdentifying int64 `json:"units_identifying"`
	UnitsSkipped     int64 `json:"units_skipped"`
	UnitsFailed      int64 `json:"units_failed"`
	BytesImported    int64 `json:"bytes_imported"`
}

// publishProgress re-reads and publishes the session, silent on failure or without an events.Bus; category_id is re-read because it can change mid-run (todo 4.9).
func (j *Job) publishProgress(ctx context.Context, sessionID int64, phase, currentUnit string) {
	publishSessionProgress(ctx, j.events, j.sessions, j.logger, sessionID, phase, currentUnit)
}

// publishSessionProgress is publishProgress for any job that works on a session.
func publishSessionProgress(
	ctx context.Context, bus *events.Bus, sessions library.ImportSessions, logger *slog.Logger,
	sessionID int64, phase, currentUnit string,
) {
	if bus == nil {
		return
	}
	session, err := sessions.Get(ctx, sessionID)
	if err != nil {
		logger.Debug("could not read session for a progress event", slog.Any("error", err))
		return
	}
	var category int64
	if session.CategoryID != nil {
		category = *session.CategoryID
	}
	bus.Publish(events.Event{
		Topic: events.TopicJob, Entity: fmt.Sprintf("import_session:%d", sessionID), CategoryID: category,
		Kind: "progress",
		Data: ImportProgress{
			SessionID: sessionID, Phase: phase, CurrentUnit: currentUnit,
			UnitsTotal: session.UnitsTotal, UnitsCommitted: session.UnitsCommitted, UnitsWaiting: session.UnitsWaiting,
			UnitsQueued: session.UnitsQueued, UnitsIdentifying: session.UnitsIdentifying(), UnitsSkipped: session.UnitsSkipped,
			UnitsFailed: session.UnitsFailed, BytesImported: session.BytesImported,
		},
	})
}

// reportProgress gives the status bar the units handled of the estimated total; best-effort.
func (j *Job) reportProgress(ctx context.Context, sessionID int64, progress *jobs.Progress) {
	session, err := j.sessions.Get(ctx, sessionID)
	if err != nil {
		return
	}
	handled := session.UnitsCommitted + session.UnitsWaiting + session.UnitsQueued + session.UnitsSkipped + session.UnitsFailed
	progress.Set(handled, session.UnitsTotal)
}

// Enqueue submits an import inspection of one source path, deduplicated by
// ActionKeyFor.
func Enqueue(ctx context.Context, queue *jobs.Queue, payload Payload) (jobs.EnqueueResult, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return jobs.EnqueueResult{}, fmt.Errorf("importjob: encode payload: %w", err)
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type:      JobType,
		ActionKey: ActionKeyOf(payload),
		Priority:  jobs.PriorityLow,
		Payload:   data,
	})
}

// importerFor is the importer of a category's media type, or of the unassigned type for a session with no library.
func (j *Job) importerFor(categoryID *int64) (importbatch.Importer, string) {
	mediaType := j.unassigned
	if categoryID != nil && j.mediaTypeOf != nil {
		mediaType = j.mediaTypeOf(*categoryID)
	}
	return j.importers[mediaType], mediaType
}

// tagEvidenceFor is the importer that reads tags for this walk: the category's, or for a Best match any library's
// type that does (a folder of tagged audio is grouped by album whichever library it ends in).
func (j *Job) tagEvidenceFor(payload Payload) importbatch.TagEvidence {
	if payload.BestMatch && payload.CategoryID == nil {
		for _, mediaType := range slices.Sorted(maps.Keys(j.importers)) {
			if tagged, ok := j.importers[mediaType].(importbatch.TagEvidence); ok {
				return tagged
			}
		}
		return nil
	}
	importer, _ := j.importerFor(payload.CategoryID)
	tagged, _ := importer.(importbatch.TagEvidence)
	return tagged
}

// walkOptions are the inspection options of a category's media type, or the loosest of every library's for a Best
// match import: the size floor, whether ebooks count, and the files asked for.
func (j *Job) walkOptions(root string, payload Payload) inspect.WalkOptions {
	var options inspect.WalkOptions
	if payload.BestMatch && payload.CategoryID == nil {
		options.MediaSizeFloorBytes, options.Books = j.loosestWalk(j.routableLibraries())
	} else if importer, _ := j.importerFor(payload.CategoryID); importer != nil {
		options.MediaSizeFloorBytes, options.Books = typeWalk(importer)
	}
	if tagged := j.tagEvidenceFor(payload); tagged != nil {
		options.TagsFor = func(ctx context.Context, relPaths []string) (inspect.TagGrouper, error) {
			return tagged.InspectTags(ctx, root, relPaths)
		}
	}
	// A Best match walk takes no type's word for which names are two works.
	if importer, _ := j.importerFor(payload.CategoryID); options.TagsFor == nil && (!payload.BestMatch || payload.CategoryID != nil) {
		if named, ok := importer.(importbatch.NameEvidence); ok {
			options.Tags = named.InspectNames(root)
		}
	}
	options.Only, options.Skip = onlyThese(payload.Only), payload.skip
	return options
}

// onlyThese is a walk's file filter; nil takes every file.
func onlyThese(files []string) map[string]bool {
	if len(files) == 0 {
		return nil
	}
	only := make(map[string]bool, len(files))
	for _, file := range files {
		only[file] = true
	}
	return only
}

// listFirst records every unit the folder holds by what a listing shows (folders and file names, no tag or content read)
// before the identifying pass starts, so the whole batch is visible as "identifying" at once, then names each one from
// its names alone. A failure only costs that early view: the identifying pass finds the same units.
func (j *Job) listFirst(ctx context.Context, sessionID int64, root string, payload Payload) {
	options := j.walkOptions(root, payload)
	options.TagsFor = nil
	if stale, err := j.sessions.ProvisionalUnits(ctx, sessionID); err == nil && len(stale) > 0 {
		j.deleteProvisional(ctx, sessionID, slices.Collect(maps.Values(stale)))
	}
	found := map[string][]int64{}
	var listed []inspect.Unit
	var listedIDs []int64
	_, err := inspect.NewWalker().Walk(ctx, j.fsys, root, inspect.WalkState{}, options,
		func(ctx context.Context, batch []inspect.Unit) error {
			units := make([]library.NewUnit, len(batch))
			for i, unit := range batch {
				evidence, err := json.Marshal(unit.Evidence)
				if err != nil {
					return err
				}
				var bytes int64
				for _, file := range unit.Media {
					bytes += file.SizeBytes
				}
				units[i] = library.NewUnit{
					RelPath: unit.Directory, Shape: string(inspect.ShapeOf(unit)), FileCount: int64(len(unit.Media)), Bytes: bytes,
					EvidenceJSON: string(evidence), Reason: model.ReasonIdentifying,
				}
			}
			ids, err := j.sessions.AddUnits(ctx, sessionID, units)
			if err != nil {
				return err
			}
			for i, id := range ids {
				found[batch[i].Directory] = append(found[batch[i].Directory], id)
			}
			listed = append(listed, batch...)
			listedIDs = append(listedIDs, ids...)
			j.provisionalMu.Lock()
			if j.provisional == nil {
				j.provisional = map[int64]map[string][]int64{}
			}
			j.provisional[sessionID] = found
			j.provisionalMu.Unlock()
			return nil
		})
	if err != nil {
		j.logger.Warn("import listing pass failed; identifying goes on without it",
			slog.Int64("session_id", sessionID), slog.Any("error", err))
		return
	}
	j.nameStage(ctx, sessionID, root, payload, listed, listedIDs)
}

// nameStageChunk is how many units one name-matching call takes, so the first matches show while the rest still wait.
const nameStageChunk = 40

// nameStage matches the listed units to works by name alone, shows each match of at least batch.NameMatchFloor on its
// provisional unit, and keeps it for the identifying pass, which commits only when the files agree.
func (j *Job) nameStage(ctx context.Context, sessionID int64, root string, payload Payload, listed []inspect.Unit, ids []int64) {
	if payload.CategoryID == nil || len(listed) == 0 {
		return
	}
	importer, _ := j.importerFor(payload.CategoryID)
	if importer == nil {
		return
	}
	session, err := j.sessions.Get(ctx, sessionID)
	if err != nil {
		return
	}
	inFolder := map[string]int{}
	for _, unit := range listed {
		inFolder[unit.Directory]++
	}
	for from := 0; from < len(listed); from += nameStageChunk {
		to := min(from+nameStageChunk, len(listed))
		request := importbatch.Request{
			SessionID: sessionID, CategoryID: *payload.CategoryID, AcquisitionID: session.AcquisitionID,
			SourcePath: root, Loose: root != payload.SourcePath, Units: listed[from:to], UnitIDs: ids[from:to], Threshold: session.Threshold,
		}
		var shown []library.UnitDecision
		for k, match := range importer.MatchUnits(ctx, importbatch.MatchRequestOf(request, true)) {
			if !match.Matched() {
				continue
			}
			unit := listed[from+k]
			j.provisionalMu.Lock()
			if j.nameMatches == nil {
				j.nameMatches = map[int64]map[string]importbatch.UnitMatch{}
			}
			if j.nameMatches[sessionID] == nil {
				j.nameMatches[sessionID] = map[string]importbatch.UnitMatch{}
			}
			j.nameMatches[sessionID][nameKey(unit)] = match
			if inFolder[unit.Directory] == 1 {
				j.nameMatches[sessionID][unit.Directory] = match
			}
			j.provisionalMu.Unlock()
			shown = append(shown, j.provisionalDecision(ctx, ids[from+k], match))
		}
		if err := j.sessions.SetUnitDecisions(ctx, sessionID, shown); err != nil {
			j.logger.Warn("import name stage could not show its matches", slog.Int64("session_id", sessionID), slog.Any("error", err))
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// provisionalDecision is a unit still being identified, carrying the work its names matched.
func (j *Job) provisionalDecision(ctx context.Context, unitID int64, match importbatch.UnitMatch) library.UnitDecision {
	title := match.Title
	if title == "" && match.External != nil {
		title = match.External.Title
	}
	if title == "" && match.WorkID != 0 && j.workTitle != nil {
		title, _ = j.workTitle(ctx, match.WorkID)
	}
	candidates := match.Candidates
	if len(candidates) == 0 || match.Title == "" {
		candidates = []model.Identification{{
			Strategy: "parse", ExternalID: match.External, Precedence: model.PrecedenceSearched, Confidence: match.Confidence,
			Evidence: []model.MatchEvidence{{Kind: "parse", Detail: title}},
		}}
		if match.External != nil {
			candidates[0].Evidence = match.External.Described(title, "", "").Evidence()
		}
	}
	decision := library.UnitDecision{
		UnitID: unitID, Decision: library.UnitQueue, Confidence: match.Confidence, Reason: model.ReasonIdentifying,
	}
	if match.WorkID != 0 {
		workID := match.WorkID
		decision.WorkID = &workID
	}
	if encoded, err := json.Marshal(candidates); err == nil {
		decision.CandidatesJSON = string(encoded)
	}
	return decision
}

// nameKey tells apart the units of one folder, such as the films lying loose in it, by their first media file.
func nameKey(unit inspect.Unit) string {
	first := ""
	for _, file := range unit.Media {
		if first == "" || file.RelPath < first {
			first = file.RelPath
		}
	}
	return unit.Directory + "\x00" + first
}

// namesOf is what the name stage matched each unit of a group to, nothing for a unit it matched to nothing.
func (j *Job) namesOf(sessionID int64, units []inspect.Unit) []importbatch.UnitMatch {
	j.provisionalMu.Lock()
	defer j.provisionalMu.Unlock()
	known := j.nameMatches[sessionID]
	if len(known) == 0 {
		return nil
	}
	names := make([]importbatch.UnitMatch, len(units))
	for index, unit := range units {
		match, found := known[nameKey(unit)]
		if !found {
			// The tags split a folder the listing showed as one unit: its name speaks for each part.
			match = known[unit.Directory]
		}
		names[index] = match
	}
	return names
}

// replaceProvisional removes the provisional units of the folders a cluster is about to record for real, so the
// session never shows a folder twice and the units stay in walk order.
func (j *Job) replaceProvisional(ctx context.Context, sessionID int64, routes []routed) {
	j.provisionalMu.Lock()
	known := j.provisional[sessionID]
	var drop []int64
	for _, route := range routes {
		drop = append(drop, known[route.unit.Directory]...)
		delete(known, route.unit.Directory)
	}
	j.provisionalMu.Unlock()
	j.deleteProvisional(ctx, sessionID, drop)
}

// dropProvisional removes what the identifying pass never replaced: a folder it found nothing in, or a split.
func (j *Job) dropProvisional(sessionID int64) {
	j.provisionalMu.Lock()
	left := j.provisional[sessionID]
	delete(j.provisional, sessionID)
	delete(j.nameMatches, sessionID)
	j.provisionalMu.Unlock()
	j.deleteProvisional(context.Background(), sessionID, slices.Concat(slices.Collect(maps.Values(left))...))
}

// deleteProvisional is best-effort: a unit left behind is still "identifying", which a resume clears.
func (j *Job) deleteProvisional(ctx context.Context, sessionID int64, ids []int64) {
	for chunk := range slices.Chunk(ids, unitChunk) {
		if err := j.sessions.DeleteUnits(ctx, sessionID, chunk); err != nil {
			j.logger.Warn("listed import units not removed", slog.Int64("session_id", sessionID), slog.Any("error", err))
			return
		}
	}
}
