package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/storage"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ruleFiguresJobType is the registered type of the sweep that counts what only settings.db's rules can find.
const ruleFiguresJobType = jobs.Type("library.rule_figures")

const ruleFiguresActionKey = "library.rule_figures"

var ruleFiguresDefinition = jobs.Definition{
	Name: "Checking libraries", Type: ruleFiguresJobType, Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 2, Task: "library_checks",
}

// ruleFiguresJob counts each library's duplicate tracks and the works that belong in another library, for the Manage >
// Files tabs. It reads every library's files, so it runs on its own schedule and never from an event; a library one fails
// on keeps its last figure.
type ruleFiguresJob struct {
	counters   library.CategoryCounters
	cache      *settings.Cache
	logger     *slog.Logger
	clock      clock.Clock
	duplicates storage.Duplicates
	suggester  workcatalog.Suggester
	checks     workcatalog.CheckStore
}

func (j ruleFiguresJob) Run(ctx context.Context, _ jobs.Job) error {
	snapshot := j.cache.Snapshot()
	roots := make(map[int64][]int64)
	for _, categoryRoot := range snapshot.CategoryRoots() {
		roots[categoryRoot.CategoryID] = append(roots[categoryRoot.CategoryID], categoryRoot.RootFolderID)
	}
	// A check reads the whole library its category belongs to, so categories of one library share it.
	checked := map[int64]apiserver.LibraryCheck{}
	for _, category := range snapshot.Categories() {
		if err := ctx.Err(); err != nil {
			return err
		}
		started := j.clock.Now()
		figures := map[string]int64{}
		if groups, err := j.duplicates.Duplicates(ctx, category.ID, roots[category.ID], library.DuplicateCountLimit); err != nil {
			j.logger.Warn("count duplicate tracks", slog.Int64("category", category.ID), slog.Any("error", err))
		} else {
			figures[library.MetricFilesDuplicates] = int64(len(groups))
		}
		duplicatesTook := j.clock.Now().Sub(started)

		firstOfLibrary := snapshot.LibraryOf(category.ID)
		check, done := checked[firstOfLibrary]
		if !done {
			var err error
			if check, err = j.suggester.Check(ctx, category.ID); err != nil {
				j.logger.Warn("count works that belong elsewhere", slog.Int64("category", category.ID), slog.Any("error", err))
			} else {
				checked[firstOfLibrary] = check
				done = true
				if err := j.checks.SaveLibraryCheck(ctx, category.ID, check, j.clock.Now()); err != nil {
					j.logger.Warn("store the library check", slog.Int64("category", category.ID), slog.Any("error", err))
				}
			}
		}
		// The check answers for the whole library and the figures are summed over categories: each records its own.
		if done {
			var own int64
			for _, work := range check.Misplaced {
				if work.FromCategoryID == category.ID {
					own++
				}
			}
			figures[library.MetricFilesBelongsElsewhere] = own
		}
		if _, err := j.counters.Record(ctx, category.ID, figures); err != nil {
			j.logger.Warn("record check figures", slog.Int64("category", category.ID), slog.Any("error", err))
		}
		j.logger.Info("library check figures counted", slog.Int64("category", category.ID),
			slog.Duration("duplicates", duplicatesTook.Round(time.Millisecond)),
			slog.Duration("total", j.clock.Now().Sub(started).Round(time.Millisecond)))
	}
	return nil
}

func (p *process) registerRuleFiguresJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(ruleFiguresDefinition); err != nil {
		return err
	}
	executor.Handle(ruleFiguresJobType, ruleFiguresJob{
		counters: library.NewCategoryCounters(p.library, clock.NewSystem()), cache: p.cache, logger: p.logger, clock: clock.NewSystem(),
		duplicates: storage.Duplicates{
			Store: library.NewDuplicates(p.library), Settings: p.cache, ByName: workcatalog.MediaTypes{Registry: p.media}.DuplicatesByName, Registry: p.media,
		},
		suggester: p.suggester(), checks: p.checkStore(),
	})
	return nil
}

// ruleFiguresAfterScan is how long after a scan the check runs, so a pass over many roots is checked once.
const ruleFiguresAfterScan = 10 * time.Minute

// recheckAfterScan queues the check behind a finished scan; one already waiting covers it.
func (p *process) recheckAfterScan(ctx context.Context) {
	if _, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: ruleFiguresJobType, ActionKey: ruleFiguresActionKey, Priority: jobs.PriorityLow, Payload: []byte("{}"),
		RunAfter: clock.NewSystem().Now().Add(ruleFiguresAfterScan),
	}); err != nil {
		p.logger.Warn("library check after a scan not queued", slog.Any("error", err))
	}
}

// enqueueRuleFigures submits one check, from the schedule or "Run now".
func (p *process) enqueueRuleFigures(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: ruleFiguresJobType, ActionKey: ruleFiguresActionKey, Priority: jobs.PriorityLow, Payload: []byte("{}"),
	})
	if err != nil {
		return result, fmt.Errorf("enqueue library check figures: %w", err)
	}
	return result, nil
}
