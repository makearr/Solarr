package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/persons"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/scanning/audiofacts"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/internal/service/librarycheck"
)

// libraryChecks is the one engine behind the audio measurements, the checks and their fixes.
func (p *process) libraryChecks() *librarycheck.Engine {
	if p.checks != nil {
		return p.checks
	}
	clk := clock.NewSystem()
	tool := p.fileTool()
	remover := p.fileRemover().Action
	p.checks = &librarycheck.Engine{
		Facts:    library.NewAudioFacts(p.library),
		Findings: library.NewFindings(p.library, clk),
		Measurer: audiofacts.Measurer{Meter: tool, FS: p.fsys},
		Probe:    tool,
		Roots:    p.checkedRoots,
		Place: func(ctx context.Context, rootFolderID, mediaObjectID int64, ids []findings.ID) error {
			return p.unidentifiedResolver().PlaceElsewhere(ctx, rootFolderID, mediaObjectID, ids)
		},
		Remover:    remover,
		Blocks:     library.NewBlockedContentStore(p.library),
		Blocklist:  library.NewBlocklistStore(p.library),
		Bin:        p.recycleBin(),
		Physical:   library.NewPhysical(p.library),
		FS:         p.fsys,
		Clock:      clk,
		Logger:     p.logger,
		TagFailure: library.TagWriteAudioChanged,
		Rescan:     p.rescanRoot,
		Retain:     func() time.Duration { return p.cache.Snapshot().RecycleBinLimits().MaxAge() },
		Tagger:     findingTagger{p},
		FillsTags:  p.writerFillsTags,
		Refresh: func(ctx context.Context, workID int64) error {
			refresher := persons.WorkRefresher{Works: library.NewWorks(p.library), Refreshing: workcatalog.MediaTypes{Registry: p.media}.RefreshingOf}
			_, err := refresher.RefreshWork(ctx, workID)
			return err
		},
	}
	return p.checks
}

// checkedRoots are the root folders of the libraries with audio checks on.
func (p *process) checkedRoots() []librarycheck.Root {
	snapshot := p.cache.Snapshot()
	var out []librarycheck.Root
	for _, category := range snapshot.Categories() {
		if !settings.LibrarySettingApplies(settings.AudioChecksKey.Def().Key, category.MediaType) || !settings.GetLibrary(snapshot, category.ID, settings.AudioChecksKey) {
			continue
		}
		for _, root := range snapshot.RootFoldersForCategory(category.ID) {
			if !slices.ContainsFunc(out, func(one librarycheck.Root) bool { return one.ID == root.ID }) {
				out = append(out, librarycheck.Root{ID: root.ID, Path: root.Path, Online: root.Online, Writable: root.Writable, ReadOnly: root.ReadOnly})
			}
		}
	}
	return out
}

func (p *process) rescanRoot(ctx context.Context, rootFolderID int64) error {
	snapshot := p.cache.Snapshot()
	for _, category := range snapshot.Categories() {
		for _, root := range snapshot.RootFoldersForCategory(category.ID) {
			if root.ID == rootFolderID {
				_, err := scan.Enqueue(ctx, p.queue, rootFolderID, category.ID, false)
				return err
			}
		}
	}
	return nil
}

func (p *process) registerLibraryCheckJobs(registry *jobs.Registry, executor *jobs.Executor) error {
	for _, definition := range []jobs.Definition{librarycheck.EvaluateDefinition, librarycheck.FixDefinition} {
		if err := registry.Register(definition); err != nil {
			return err
		}
	}
	engine := p.libraryChecks()
	executor.Handle(librarycheck.EvaluateJobType, &librarycheck.EvaluateJob{Engine: engine, OthersWaiting: func(ctx context.Context) bool {
		waiting, err := p.queue.ClaimableIn(ctx, jobs.PoolFiles)
		return err != nil || waiting > 0
	}})
	executor.Handle(librarycheck.FixJobType, p.unlessSafe(engine))
	return nil
}

func (p *process) enqueueLibraryChecks(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{
		Type: librarycheck.EvaluateJobType, ActionKey: string(librarycheck.EvaluateJobType), Priority: jobs.PriorityLow, Payload: []byte("{}"),
	})
}

// libraryFindings satisfies apiserver.LibraryFindings over the store, the queue and the engine.
type libraryFindings struct {
	store  library.Findings
	engine *librarycheck.Engine
	queue  *jobs.Queue
}

func (p *process) findingsAPI() apiserver.LibraryFindings {
	engine := p.libraryChecks()
	return libraryFindings{store: engine.Findings, engine: engine, queue: p.queue}
}

func findingRow(one library.Finding) apiserver.FindingRow {
	return apiserver.FindingRow{
		ID: one.ID, SubjectID: one.SubjectID, RootFolderID: one.RootFolderID, WorkID: one.WorkID, CreatedAt: one.CreatedAt,
		ResolvedAt: one.ResolvedAt, WentAway: one.State == findings.Fixed && one.Resolution == findings.ResolvedPassed, Check: one.Check, Kind: one.Kind, State: one.State, Path: one.Label, BatchID: one.BatchID,
		Evidence: one.Evidence, AskedAt: one.AskedAt,
	}
}

func (l libraryFindings) ListFindings(ctx context.Context, query apiserver.FindingQuery, beforeID int64, limit int) ([]apiserver.FindingRow, error) {
	found, err := l.store.List(ctx, library.FindingFilter{State: query.State, Checks: query.Checks, RootFolderIDs: query.RootFolderIDs, WorkID: query.WorkID}, beforeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.FindingRow, len(found))
	for index, one := range found {
		out[index] = findingRow(one)
	}
	return out, nil
}

func (l libraryFindings) Finding(ctx context.Context, id int64) (apiserver.FindingRow, bool, error) {
	one, err := l.store.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return apiserver.FindingRow{}, false, nil
	}
	if err != nil {
		return apiserver.FindingRow{}, false, err
	}
	return findingRow(one), true, nil
}

func (l libraryFindings) OpenFindings(ctx context.Context, rootFolderIDs []int64) (map[findings.Key]int64, error) {
	return l.store.OpenCounts(ctx, rootFolderIDs)
}

func (l libraryFindings) SetDismissed(ctx context.Context, id int64, dismissed bool) (bool, error) {
	from, to := findings.Open, findings.Dismissed
	if !dismissed {
		from, to = to, from
	}
	return l.store.Move(ctx, id, from, to, "", "")
}

func (l libraryFindings) QueueFix(ctx context.Context, request apiserver.FindingsRunRequest) (string, error) {
	batch := strconv.FormatInt(l.engine.Clock.Now().UnixNano(), 36)
	return batch, l.enqueue(ctx, librarycheck.FixPayload{BatchID: batch, Selection: librarycheck.Selection{
		IDs: request.IDs, Checks: request.Checks, Roots: request.Roots, Excluded: request.Excluded,
	}})
}

func (l libraryFindings) QueueUndo(ctx context.Context, batchID string, findingID int64) error {
	return l.enqueue(ctx, librarycheck.FixPayload{BatchID: batchID, Undo: true, FindingID: findingID})
}

func (l libraryFindings) enqueue(ctx context.Context, payload librarycheck.FixPayload) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = l.queue.Enqueue(ctx, jobs.Request{
		Type: librarycheck.FixJobType, ActionKey: librarycheck.ActionKey(payload.BatchID, payload.Undo, payload.FindingID),
		Priority: jobs.PriorityInteractive, Payload: encoded,
	})
	return err
}

func (l libraryFindings) FindingsRun(ctx context.Context, batchID string, undo bool, findingID int64) (apiserver.FindingsRunReport, error) {
	// Asked before the report: a run ending in between has stored its report by then.
	active, err := l.queue.HasActive(ctx, librarycheck.ActionKey(batchID, undo, findingID))
	if err != nil {
		return apiserver.FindingsRunReport{}, err
	}
	state, err := l.engine.RunState(ctx, batchID, undo, findingID, active)
	return apiserver.FindingsRunReport{Finished: state.Finished, Lost: state.Lost, Done: state.Outcome.Done, Asked: state.Outcome.Asked, Kept: state.Outcome.Kept}, err
}

// openFindings is how many library problems are open anywhere.
func (p *process) openFindings(ctx context.Context) (int64, error) {
	var roots []int64
	for _, root := range p.cache.Snapshot().RootFolders() {
		roots = append(roots, root.ID)
	}
	counts, err := p.libraryChecks().Findings.OpenCounts(ctx, roots)
	var total int64
	for _, count := range counts {
		total += count
	}
	return total, err
}
