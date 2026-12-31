package transcoder

import (
	"context"
	"path"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// Order is all Produce needs of a video or audio conversion: nothing is read from a database or the settings for it, so
// it can be made on another machine.
type Order struct {
	MediaObjectID, CategoryID int64
	Kind                      string
	// State is the item's record of earlier attempts and the pass it is on.
	State ItemState
	// Source is the file to convert, RelPath what it is called in the interface and the log.
	Source, RelPath string
	SourceBytes     int64
	File            transcode.File
	Target          settings.QualityTarget
	Setup           settings.TranscodeSetup
	Revision        int64
	Override        Override
	Plan            Plan
	Languages       Languages
	// WorkDir is the root whose recycle bin folder takes the result.
	WorkDir string
	// Lane is the place the machine that converts was given, which decides the engines it may start with; empty leaves it free.
	Lane Lane
}

// Hooks are what Produce tells the asking side while it works.
type Hooks struct {
	Progress *jobs.Progress
	// Laddered keeps the next pass before it starts, so an interruption resumes there.
	Laddered func(ctx context.Context, state ItemState) error
}

// Product is a checked result: accepted and waiting at Output to take its place, or refused for good.
type Product struct {
	Accepted bool
	Outcome  Outcome
	Result   transcode.File
	Engine   transcode.Accel
	Pass     int
	Seconds  int64
	Output   string
	// State is the item's record after the passes.
	State ItemState
}

// Conversion is one Order on its way to the machine that makes it.
type Conversion struct {
	Order Order
	// Engines are the ones this machine would use; empty leaves the choice to the machine that converts.
	Engines []transcode.Accel
	Hooks   Hooks
	// Lanes are the places the conversion could take on a machine, best first; none where that machine cannot make it.
	Lanes func(machine Hardware) []Lane
	// Taken is told the machine that takes it, "" for this one; it may be told again when another takes over.
	Taken func(node string, on Hardware)
}

// Convert is Produce with this machine choosing the engines when none are named.
func (s *Service) Convert(ctx context.Context, order Order, engines []transcode.Accel, hooks Hooks) (Product, error) {
	if len(engines) == 0 {
		var err error
		if engines, err = s.enginesFor(order.run(hooks.Progress)); err != nil {
			return Product{}, err
		}
	}
	return s.Produce(ctx, order, engines, hooks)
}

// OwnOutput says rel, below a root folder, is a conversion result of the item.
func OwnOutput(rel string, mediaObjectID int64) bool {
	return path.Dir(rel) == path.Join(library.RecycleBinDirectory, WorkDirectory) &&
		strings.HasPrefix(path.Base(rel), strconv.FormatInt(mediaObjectID, 10)+".")
}

func orderOf(run *fileRun) Order {
	return Order{
		MediaObjectID: run.item.MediaObjectID, CategoryID: run.item.CategoryID, Kind: run.item.Kind, State: itemStateOf(run.item),
		Source: run.abs, RelPath: run.relPath, SourceBytes: run.info.Size, File: run.source, Target: run.target,
		Setup: run.setup(), Revision: run.stored.Revision, Override: run.override, Plan: run.plan, Languages: run.wanted,
		WorkDir: run.workRoot().Path,
	}
}

func (o Order) run(progress *jobs.Progress) *fileRun {
	return &fileRun{
		item: library.TranscodeItem{
			MediaObjectID: o.MediaObjectID, CategoryID: o.CategoryID, Kind: o.Kind,
			Attempts: int64(o.State.Attempts), Pass: int64(o.State.Pass), Interrupted: o.State.Interrupted, FailureCode: o.State.FailureCode,
		},
		target: o.Target, stored: settings.StoredTranscodeSetup{Setup: o.Setup, Revision: o.Revision}, override: o.Override,
		root: settings.RootFolder{Path: o.WorkDir}, relPath: o.RelPath, abs: o.Source, source: o.File,
		info: fsx.FileInfo{Size: o.SourceBytes}, plan: o.Plan, wanted: o.Languages, progress: progress,
	}
}

// Produce encodes, steps down the engines and the ladder, and checks each result; a refused output is removed.
func (s *Service) Produce(ctx context.Context, order Order, engines []transcode.Accel, hooks Hooks) (Product, error) {
	run := order.run(hooks.Progress)
	engines = enginesFrom(order.Plan, engines, order.Lane)
	if damaged, err := s.sourceDamage(ctx, run); err != nil || len(damaged) > 0 {
		return refusedForGood(run, damaged), err
	}
	pass, hopeless, err := s.fittingPass(ctx, run, engines, run.passAt(), hooks)
	if err != nil {
		return Product{}, err
	}
	if len(hopeless) > 0 {
		return refusedForGood(run, hopeless), nil
	}
	for {
		output := s.outputPath(run, pass.Pass)
		started := s.Clock.Now()
		s.Logger.Info("transcode: pass started", "id", order.MediaObjectID, "file", run.relPath, "pass", pass.Pass, "engines", engines)
		used, err := s.encode(ctx, run, engines, pass, output)
		if err != nil {
			s.discard(output)
			return Product{}, err
		}
		outcome, result, err := s.judgeResult(ctx, run, output)
		if err != nil {
			s.discard(output)
			return Product{}, err
		}
		seconds := int64(s.Clock.Since(started).Seconds())
		if outcome.Accepted {
			s.Logger.Info("transcode: pass accepted", "id", order.MediaObjectID, "file", run.relPath, "pass", pass.Pass, "engine", used,
				"original_bytes", run.info.Size, "result_bytes", result.SizeBytes, "seconds", seconds)
			return Product{Accepted: true, Outcome: outcome, Result: result, Engine: used, Pass: pass.Pass, Seconds: seconds,
				Output: output, State: itemStateOf(run.item)}, nil
		}
		s.discard(output)
		s.Logger.Info("transcode: pass refused", "id", order.MediaObjectID, "file", run.relPath, "pass", pass.Pass, "engine", used,
			"reasons", outcome.Failures, "seconds", seconds)
		next, laddered := NextPass(order.Setup, order.Plan, pass, outcome.Failures)
		state := AfterRefused(itemStateOf(run.item), outcome.Failures, next, laddered)
		if !laddered {
			return Product{Outcome: outcome, State: state}, nil
		}
		pass = next
		run.item.Pass = int64(state.Pass)
		if err := hooks.Laddered(ctx, state); err != nil {
			return Product{}, err
		}
	}
}

// refusedForGood is a file that is not converted at all: retrying the same way would end the same way.
func refusedForGood(run *fileRun, failures []Reason) Product {
	if len(failures) == 0 {
		return Product{}
	}
	state := itemStateOf(run.item)
	state.State, state.FailureCode, state.Interrupted = StateFailed, string(failures[0].Code), false
	return Product{Outcome: Outcome{Failures: failures}, State: state}
}
