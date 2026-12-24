// Package librarycheck runs the library checks over measured files and carries out the fixes a finding offers.
package librarycheck

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/audiofacts"
)

// chunk is how many files one read and one write take.
const chunk = 200

// Root is a root folder of a library that is checked.
type Root struct {
	ID       int64
	Path     string
	Online   bool
	Writable bool
	ReadOnly bool
}

// TagReader probes a file, as a fix does before it removes anything.
type TagReader interface {
	ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error)
}

// Engine evaluates and fixes. Roots lists the roots of libraries with audio checks on.
type Engine struct {
	Facts     library.AudioFacts
	Findings  library.Findings
	Measurer  audiofacts.Measurer
	Probe     TagReader
	Roots     func() []Root
	Remover   library.RemoveAndBlock
	Blocks    library.BlockedContentStore
	Blocklist library.BlocklistStore
	Bin       library.RecycleBin
	Physical  library.Physical
	FS        fsx.FS
	Clock     clock.Clock
	Logger    *slog.Logger
	// Rescan reads a root again, so a restored file is registered.
	Rescan func(ctx context.Context, rootFolderID int64) error
	// TagFailure is what the tag writer records when a write changed the audio.
	TagFailure string
	// Retain is how long the recycle bin keeps what a fix removes: the person's own setting.
	Retain func() time.Duration

	mu      sync.Mutex
	pending map[int64]library.UnmeasuredAudio
	// reports keeps what recent runs did, oldest first in reportOrder.
	reports     map[string]Report
	reportOrder []string
}

// onlineRoots are the checked roots that answer now: an offline one raises nothing and loses nothing.
func (e *Engine) onlineRoots() ([]Root, []int64) {
	var roots []Root
	var ids []int64
	for _, root := range e.Roots() {
		if root.Online {
			roots = append(roots, root)
			ids = append(ids, root.ID)
		}
	}
	return roots, ids
}

func (e *Engine) root(id int64) (Root, bool) {
	for _, root := range e.Roots() {
		if root.ID == id {
			return root, true
		}
	}
	return Root{}, false
}

// ListUnmeasured pages through the files to measure, by id.
func (e *Engine) ListUnmeasured(ctx context.Context, afterID, limit int64) ([]library.UnmeasuredFile, error) {
	_, ids := e.onlineRoots()
	if len(ids) == 0 {
		return nil, nil
	}
	found, err := e.Facts.ListUnmeasured(ctx, ids, afterID, int(limit))
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// A sweep lists several pages before it measures the first.
	if e.pending == nil || afterID == 0 {
		e.pending = make(map[int64]library.UnmeasuredAudio, len(found))
	}
	out := make([]library.UnmeasuredFile, len(found))
	for index, file := range found {
		e.pending[file.MediaObjectID] = file
		out[index] = library.UnmeasuredFile{MediaObjectID: file.MediaObjectID, SizeBytes: file.SizeBytes, RootFolderID: file.RootFolderID, RelPath: file.RelPath}
	}
	return out, nil
}

// MeasureFile measures a file ListUnmeasured named, keeps the facts and records what the checks see. A file that
// cannot be measured is left as unknown and asked again by the next sweep.
func (e *Engine) MeasureFile(ctx context.Context, file library.UnmeasuredFile) error {
	e.mu.Lock()
	probed, found := e.pending[file.MediaObjectID]
	delete(e.pending, file.MediaObjectID)
	e.mu.Unlock()
	root, rooted := e.root(file.RootFolderID)
	if !found || !rooted || !root.Online {
		return nil
	}
	facts, err := e.Measurer.Measure(ctx, path.Join(root.Path, file.RelPath), mediatool.Measured{
		Duration: time.Duration(probed.DurationMs) * time.Millisecond, AudioCodec: probed.AudioCodec,
		SampleRate: probed.SampleRate, BitDepth: probed.BitDepth,
	})
	if err != nil {
		return err
	}
	if err := e.Facts.Store(ctx, file.MediaObjectID, file.SizeBytes, facts, e.Clock.Now().Unix()); err != nil {
		return err
	}
	subject, found, err := e.Facts.Subject(ctx, []int64{root.ID}, e.TagFailure, file.MediaObjectID)
	if err != nil || !found {
		return err
	}
	return e.Findings.Record(ctx, observe(subject))
}

func observe(subject library.AudioSubject) []findings.Observation {
	verdicts := findings.EvaluateAudio(findings.AudioFile{Facts: subject.Facts, KnownMs: subject.KnownMs, TagAudioChanged: subject.TagAudioChanged})
	out := make([]findings.Observation, len(verdicts))
	for index, verdict := range verdicts {
		out[index] = findings.Observation{
			Check: verdict.Check, Kind: findings.SubjectFile, SubjectID: subject.MediaObjectID, RootFolderID: subject.RootFolderID,
			WorkID: subject.WorkID, Label: subject.RelPath, Failing: verdict.Failing, Evidence: verdict.Evidence,
		}
	}
	return out
}

// Evaluate judges every measured file on the online roots again; progress is told how many files each chunk held.
// It answers the last file judged when stop says to make way, and 0 when it is through.
func (e *Engine) Evaluate(ctx context.Context, afterID int64, progress func(int), stop func() bool) (int64, error) {
	_, ids := e.onlineRoots()
	if len(ids) == 0 {
		return 0, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return afterID, err
		}
		subjects, err := e.Facts.Subjects(ctx, ids, e.TagFailure, afterID, chunk)
		if err != nil {
			return afterID, fmt.Errorf("librarycheck: %w", err)
		}
		var observations []findings.Observation
		for _, subject := range subjects {
			observations = append(observations, observe(subject)...)
		}
		if err := e.Findings.Record(ctx, observations); err != nil {
			return afterID, fmt.Errorf("librarycheck: %w", err)
		}
		progress(len(subjects))
		if len(subjects) < chunk {
			return 0, nil
		}
		afterID = subjects[len(subjects)-1].MediaObjectID
		if stop != nil && stop() {
			return afterID, nil
		}
	}
}
