package librarycheck

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/audiotruth"
	"github.com/makearr/Solarr/internal/identify/findings"
)

// Why a fix left a finding alone, worded by the web catalogue (finding.kept.<code>).
const (
	KeptNotFixable  = "not_fixable"
	KeptOffline     = "root_offline"
	KeptReadOnly    = "root_read_only"
	KeptUnmeasured  = "not_measured_again"
	KeptPasses      = "passes_now"
	KeptOtherCopy   = "other_copy_passes"
	KeptNotOpen     = "no_longer_open"
	KeptFailed      = "fix_failed"
	KeptNotRestored = "not_restored"
	KeptNotUndoable = "nothing_to_undo"
	KeptNothing     = "nothing_to_fill"
	KeptLinked      = "linked_to_download"
	KeptRecent      = "changed_recently"
	KeptAsked       = "asked_recently"
)

// askAgainAfter is how long a run over a filter leaves an album alone that was asked about.
const askAgainAfter = 30 * 24 * time.Hour

// asked is fixOne's answer for an album the providers were asked about: not fixed, only asked.
const asked = "asked"

// Outcome is what a fix or an undo did.
type Outcome struct {
	Done int
	// Asked counts the albums asked about again; their findings stay open until a check passes.
	Asked int
	// Kept counts what was left alone, by reason.
	Kept map[string]int
}

func (o *Outcome) keep(reason string) {
	if o.Kept == nil {
		o.Kept = map[string]int{}
	}
	o.Kept[reason]++
}

// resolution is what closed a finding by a fix, which undo reads.
type resolution struct {
	By          string  `json:"by"`
	Recycled    []int64 `json:"recycled,omitempty"`
	BlockID     int64   `json:"block_id,omitempty"`
	BlocklistID int64   `json:"blocklist_id,omitempty"`
	// Tagged says the fix wrote tags, logged under the finding's batch.
	Tagged bool `json:"tagged,omitempty"`
	// With is the finding whose fix removed the file this one is about too; undoing either brings the file back.
	With int64 `json:"with,omitempty"`
	// Moved says the fix moved the file to another title; undoing moves it back.
	Moved bool `json:"moved,omitempty"`
}

// Tagger writes the tag findings' fixes into one file and takes them back.
type Tagger interface {
	// Fill writes what is known into the empty fields, logged as runID; it answers why it wrote nothing, or "".
	Fill(ctx context.Context, runID string, rootFolderID, mediaObjectID int64) (string, error)
	// Restore puts back what Fill wrote; false when nothing could be.
	Restore(ctx context.Context, runID string, rootFolderID, mediaObjectID int64) (bool, error)
}

const byFix = "fix"

// Selection names what a fix run works on: chosen findings, or every open finding of the filter but the excluded.
type Selection struct {
	IDs      []int64        `json:"ids,omitempty"`
	Checks   []findings.Key `json:"checks,omitempty"`
	Roots    []int64        `json:"roots,omitempty"`
	Excluded []int64        `json:"excluded,omitempty"`
}

// Fix fixes the selection under one batch id. A filter selects safe checks only: a destructive one is chosen by id.
func (e *Engine) Fix(ctx context.Context, batchID string, selection Selection, progress func(int)) (Outcome, error) {
	var outcome Outcome
	// bulk is a run over a filter, which leaves alone what was asked about lately; a person's own choice always asks.
	bulk := len(selection.IDs) == 0
	askedNow := map[int64]bool{}
	one := func(id int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		finding, err := e.Findings.Get(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if finding.State != findings.Open {
			return nil
		}
		var reason string
		switch {
		case asksProviders(finding) && askedNow[finding.SubjectID]:
			// The album's other finding was answered by the ask just made.
			return nil
		case bulk && asksProviders(finding) && e.Clock.Now().Sub(time.Unix(finding.AskedAt, 0)) < askAgainAfter:
			reason = KeptAsked
		default:
			reason, err = e.fixOne(ctx, batchID, finding)
		}
		if err != nil {
			e.Logger.WarnContext(ctx, "fix a finding", slog.Int64("finding_id", id), slog.Any("error", err))
			reason = KeptFailed
		}
		switch reason {
		case "":
			closed, err := e.closedWith(ctx, finding)
			if err != nil {
				return err
			}
			outcome.Done += 1 + len(closed)
		case asked:
			outcome.Asked++
			askedNow[finding.SubjectID] = true
		default:
			outcome.keep(reason)
		}
		progress(1)
		return nil
	}
	for _, id := range selection.IDs {
		if err := one(id); err != nil {
			return outcome, err
		}
	}
	if len(selection.IDs) > 0 {
		return outcome, nil
	}
	var safe []findings.Key
	for _, key := range selection.Checks {
		if check, found := findings.Lookup(key); found && check.Nature == findings.Safe {
			safe = append(safe, key)
		}
	}
	if len(safe) == 0 || len(selection.Roots) == 0 {
		return outcome, nil
	}
	filter := library.FindingFilter{State: findings.Open, Checks: safe, RootFolderIDs: selection.Roots}
	before := int64(0)
	for {
		page, err := e.Findings.List(ctx, filter, before, chunk)
		if err != nil {
			return outcome, err
		}
		for _, finding := range page {
			if slices.Contains(selection.Excluded, finding.ID) {
				continue
			}
			if err := one(finding.ID); err != nil {
				return outcome, err
			}
		}
		if len(page) < chunk {
			return outcome, nil
		}
		before = page[len(page)-1].ID
	}
}

// fixOne removes one failing file, or answers why it was kept. The file is measured again right before: only one
// that fails twice goes to the recycle bin.
func (e *Engine) fixOne(ctx context.Context, batchID string, finding library.Finding) (string, error) {
	check, found := findings.Lookup(finding.Check)
	switch {
	case found && check.Action == findings.FillTags && finding.Kind == findings.SubjectFile:
		return e.fillTags(ctx, batchID, finding)
	case found && check.Action == findings.Accept && finding.Kind == findings.SubjectWork:
		return e.accept(ctx, finding)
	case found && check.Action == findings.Accept && finding.Kind == findings.SubjectFile:
		return e.moveFile(ctx, batchID, finding)
	case asksProviders(finding):
		return e.refreshAlbum(ctx, finding)
	case !found || check.Action != findings.Replace || finding.Kind != findings.SubjectFile:
		return KeptNotFixable, nil
	}
	// Every copy goes, so every copy has to be on a root that allows it.
	copies, err := e.Physical.PathsForObject(ctx, finding.SubjectID)
	if err != nil {
		return "", err
	}
	places := make([]place, len(copies))
	for index, one := range copies {
		places[index] = place{one.RootFolderID, one.RelPath}
		other, found := e.root(one.RootFolderID)
		switch {
		case !found || !other.Online:
			return KeptOffline, nil
		case other.ReadOnly || !other.Writable:
			return KeptReadOnly, nil
		}
	}
	root, found := e.root(finding.RootFolderID)
	if !found {
		return KeptOffline, nil
	}
	if err := e.confirm(ctx, root, finding, places); err != nil {
		var kept keptError
		if errors.As(err, &kept) {
			// A run cut off between blocking and removing left a block nothing else would ever lift.
			if kept.reason == KeptPasses {
				orphan, findErr := e.cutOffBlock(ctx, finding)
				if findErr != nil {
					return "", findErr
				}
				e.unblock(ctx, resolution{BlockID: orphan})
			}
			return kept.reason, nil
		}
		return "", err
	}

	hashes, err := e.Findings.Hashes(ctx, finding.SubjectID)
	if err != nil {
		return "", err
	}
	request := library.RemoveAndBlockRequest{
		MediaObjectID: finding.SubjectID, RecycleBin: true, RecycleReason: library.ReasonJunk, RecycleRetain: e.Retain(), Reopen: true,
		Block: hashes.OSHash != "" || hashes.QuickHash != "", OSHash: hashes.OSHash, QuickHash: hashes.QuickHash,
		BlockReason: library.BlockReasonCorrupt, BlockNote: string(finding.Check), BlockTitle: path.Base(finding.Label),
		BlockSource: library.BlockSourceUser, At: e.Clock.Now().Unix(),
	}
	earlier, err := e.cutOffBlock(ctx, finding)
	if err != nil {
		return "", err
	}
	// It is this fix's block to undo, not a second one to add.
	request.Block = request.Block && earlier == 0
	release, known, err := e.Findings.Release(ctx, finding.SubjectID)
	if err != nil {
		return "", err
	}
	if known && (release.GUID != "" || release.ContentHash != "") {
		already, err := e.Blocklist.IsBlocked(ctx, release.IndexerID, release.GUID, release.ContentHash, request.At)
		if err != nil {
			return "", err
		}
		if !already {
			request.Blocklist, request.IndexerID, request.GUID, request.ContentHash = true, release.IndexerID, release.GUID, release.ContentHash
			request.BlocklistTitle, request.DesiredItemID = release.Title, release.DesiredItemID
		}
	}

	// Marked fixed before the file goes: removing a file drops its findings that are not.
	moved, err := e.Findings.Move(ctx, finding.ID, findings.Open, findings.Fixed, findings.FixStarted, batchID)
	if err != nil {
		return "", err
	}
	// Another run, or a dismissal, took it while the file was being measured.
	if !moved {
		return KeptNotOpen, nil
	}
	// The file's other problems leave with it, and come back with it.
	siblings, err := e.takeSiblings(ctx, finding, batchID)
	if err != nil {
		_, moveErr := e.Findings.Move(context.WithoutCancel(ctx), finding.ID, findings.Fixed, findings.Open, "", "")
		return "", errors.Join(err, moveErr)
	}
	result, err := e.Remover.Do(ctx, request)
	done := resolution{By: byFix, BlockID: earlier}
	for _, entry := range result.RecycledPaths {
		done.Recycled = append(done.Recycled, entry.ID)
	}
	if result.Block != nil {
		done.BlockID = result.Block.ID
	}
	if result.Blocklisted != nil {
		done.BlocklistID = result.Blocklisted.ID
	}
	// What did happen is recorded even when a later step failed, so it can be undone.
	record := context.WithoutCancel(ctx)
	if err != nil && len(done.Recycled) == 0 {
		e.unblock(record, done)
		_, moveErr := e.Findings.Move(record, finding.ID, findings.Fixed, findings.Open, "", "")
		return "", errors.Join(err, moveErr, e.moveAll(record, siblings, findings.Fixed, findings.Open, "", ""))
	}
	_, moveErr := e.Findings.Move(record, finding.ID, findings.Fixed, findings.Fixed, encode(done), batchID)
	settled := e.moveAll(record, siblings, findings.Fixed, findings.Fixed, encode(resolution{By: byFix, With: finding.ID}), batchID)
	return "", errors.Join(err, moveErr, settled)
}

// takeSiblings takes the other open findings a removal of the same file answers.
func (e *Engine) takeSiblings(ctx context.Context, finding library.Finding, batchID string) ([]library.Finding, error) {
	open, err := e.Findings.OfFile(ctx, finding.SubjectID, findings.Open)
	if err != nil {
		return nil, err
	}
	siblings := slices.DeleteFunc(open, func(other library.Finding) bool {
		check, found := findings.Lookup(other.Check)
		return !found || check.Action != findings.Replace
	})
	return siblings, e.moveAll(ctx, siblings, findings.Open, findings.Fixed, findings.FixStarted, batchID)
}

func (e *Engine) moveAll(ctx context.Context, found []library.Finding, from, to findings.State, resolved, batchID string) error {
	var failed error
	for _, one := range found {
		_, err := e.Findings.Move(ctx, one.ID, from, to, resolved, batchID)
		failed = errors.Join(failed, err)
	}
	return failed
}

// closedWith are the findings the fix of this one closed along with it.
func (e *Engine) closedWith(ctx context.Context, finding library.Finding) ([]library.Finding, error) {
	fixed, err := e.Findings.OfFile(ctx, finding.SubjectID, findings.Fixed)
	return slices.DeleteFunc(fixed, func(other library.Finding) bool {
		done, ok := undoable(other)
		return !ok || done.With != finding.ID
	}), err
}

// fillTags fills one file's empty fields. The writer reads the file again itself and only ever fills.
func (e *Engine) fillTags(ctx context.Context, batchID string, finding library.Finding) (string, error) {
	if e.Tagger == nil {
		return KeptNotFixable, nil
	}
	root, found := e.root(finding.RootFolderID)
	switch {
	case !found || !root.Online:
		return KeptOffline, nil
	case root.ReadOnly || !root.Writable:
		return KeptReadOnly, nil
	}
	return e.apply(ctx, batchID, finding, resolution{By: byFix, Tagged: true}, func() (string, error) {
		return e.Tagger.Fill(ctx, batchID, finding.RootFolderID, finding.SubjectID)
	})
}

// asksProviders says whether a fix of it only asks for the album again.
func asksProviders(finding library.Finding) bool {
	check, found := findings.Lookup(finding.Check)
	return found && check.Action == findings.Refetch && finding.Kind == findings.SubjectWork
}

// refreshAlbum asks the providers again for an album that still fails now. The finding stays open: only a check that
// passes closes it, and the providers may have nothing more.
func (e *Engine) refreshAlbum(ctx context.Context, finding library.Finding) (string, error) {
	_, ids := e.onlineRoots()
	if e.Refresh == nil {
		return KeptNotFixable, nil
	}
	albums, err := e.Facts.Albums(ctx, ids, 0, finding.SubjectID, 1)
	if err != nil {
		return "", err
	}
	if len(albums) == 0 {
		return KeptOffline, nil
	}
	for _, seen := range observeAlbum(albums[0]) {
		if seen.Check == finding.Check && !seen.Failing {
			if err := e.Findings.Record(ctx, []findings.Observation{seen}); err != nil {
				return "", err
			}
			return KeptPasses, nil
		}
	}
	if err := e.Refresh(ctx, finding.SubjectID); err != nil {
		return "", err
	}
	return asked, e.Findings.Asked(context.WithoutCancel(ctx), finding.SubjectID, e.Clock.Now().Unix())
}

// apply takes the finding, does the work and hands it back when nothing was done.
func (e *Engine) apply(ctx context.Context, batchID string, finding library.Finding, done resolution, work func() (string, error)) (string, error) {
	moved, err := e.Findings.Move(ctx, finding.ID, findings.Open, findings.Fixed, findings.FixStarted, batchID)
	if err != nil {
		return "", err
	}
	if !moved {
		return KeptNotOpen, nil
	}
	reason, err := work()
	record := context.WithoutCancel(ctx)
	if reason != "" || err != nil {
		_, moveErr := e.Findings.Move(record, finding.ID, findings.Fixed, findings.Open, "", "")
		return reason, errors.Join(err, moveErr)
	}
	_, err = e.Findings.Move(record, finding.ID, findings.Fixed, findings.Fixed, encode(done), batchID)
	return "", err
}

// cutOffBlock is the block an earlier fix of this check wrote for this file's bytes and never reported; 0 when none.
func (e *Engine) cutOffBlock(ctx context.Context, finding library.Finding) (int64, error) {
	hashes, err := e.Findings.Hashes(ctx, finding.SubjectID)
	if err != nil {
		return 0, err
	}
	blocks, err := e.Blocks.FindByHash(ctx, hashes.OSHash, hashes.QuickHash, e.Clock.Now().Unix())
	if err != nil {
		return 0, err
	}
	for _, block := range blocks {
		if block.Reason == library.BlockReasonCorrupt && block.Note == string(finding.Check) && block.Source == library.BlockSourceUser {
			return block.ID, nil
		}
	}
	return 0, nil
}

type keptError struct{ reason string }

func (k keptError) Error() string { return "kept: " + k.reason }

// place is one path of a file that has several.
type place struct {
	rootID  int64
	relPath string
}

// confirm probes and measures every copy now and errs unless each still fails the check; unknown is not failing.
func (e *Engine) confirm(ctx context.Context, root Root, finding library.Finding, copies []place) error {
	subject, found, err := e.Facts.Subject(ctx, []int64{root.ID}, e.TagFailure, finding.SubjectID)
	if err != nil {
		return err
	}
	// No current facts, or the file has moved since: what was judged is not what is there.
	if !found || subject.RelPath != finding.Label {
		return keptError{KeptUnmeasured}
	}
	facts, size, known := e.measureCopy(ctx, path.Join(root.Path, finding.Label))
	if !known {
		return keptError{KeptUnmeasured}
	}
	subject.Facts = facts
	seen, judged := e.observed(subject, finding.Check)
	if !judged {
		return keptError{KeptUnmeasured}
	}
	if !seen.Failing {
		if err := e.Facts.Store(ctx, finding.SubjectID, size, facts, e.Clock.Now().Unix()); err != nil {
			return err
		}
		if err := e.Findings.Record(ctx, []findings.Observation{seen}); err != nil {
			return err
		}
		return keptError{KeptPasses}
	}
	for _, one := range copies {
		if one.rootID == finding.RootFolderID && one.relPath == finding.Label {
			continue
		}
		other, found := e.root(one.rootID)
		if !found {
			return keptError{KeptOffline}
		}
		facts, _, known := e.measureCopy(ctx, path.Join(other.Path, one.relPath))
		if !known {
			return keptError{KeptUnmeasured}
		}
		subject.Facts = facts
		seen, judged := e.observed(subject, finding.Check)
		switch {
		case !judged:
			return keptError{KeptUnmeasured}
		case !seen.Failing:
			return keptError{KeptOtherCopy}
		}
	}
	return nil
}

// measureCopy answers false when nothing about the file could be told.
func (e *Engine) measureCopy(ctx context.Context, filePath string) (audiotruth.Facts, int64, bool) {
	info, err := e.FS.Stat(filePath)
	if err != nil {
		return audiotruth.Facts{}, 0, false
	}
	probes, err := e.Probe.ReadTags(ctx, []string{filePath})
	if err != nil || len(probes) != 1 || probes[0].Err != nil {
		return audiotruth.Facts{}, 0, false
	}
	facts, err := e.Measurer.Measure(ctx, filePath, probes[0].Measured)
	return facts, info.Size, err == nil
}

func (e *Engine) observed(subject library.AudioSubject, check findings.Key) (findings.Observation, bool) {
	for _, seen := range e.observe(subject) {
		if seen.Check == check {
			return seen, true
		}
	}
	return findings.Observation{}, false
}

func encode(done resolution) string {
	encoded, _ := json.Marshal(done)
	return string(encoded)
}

// undoable answers what a fix did to a finding it can still take back.
func undoable(finding library.Finding) (resolution, bool) {
	var done resolution
	ok := finding.State == findings.Fixed && json.Unmarshal([]byte(finding.Resolution), &done) == nil && done.By == byFix && (len(done.Recycled) > 0 || done.Tagged || done.With != 0 || done.Moved)
	return done, ok
}

func (e *Engine) restore(ctx context.Context, findingID int64, entries []int64) bool {
	for _, entry := range entries {
		if _, err := e.Bin.Restore(ctx, entry); err != nil && !errors.Is(err, library.ErrAlreadyRestored) {
			e.Logger.WarnContext(ctx, "restore a fixed file", slog.Int64("finding_id", findingID), slog.Any("error", err))
			return false
		}
	}
	return true
}

func (e *Engine) unblock(ctx context.Context, done resolution) {
	if done.BlockID != 0 {
		if err := e.Blocks.Remove(ctx, done.BlockID); err != nil {
			e.Logger.WarnContext(ctx, "lift a block", slog.Any("error", err))
		}
	}
	if done.BlocklistID != 0 {
		if err := e.Blocklist.Remove(ctx, done.BlocklistID); err != nil {
			e.Logger.WarnContext(ctx, "lift a release block", slog.Any("error", err))
		}
	}
}

// Undo brings back what a batch, or one finding of it, removed: the files from the recycle bin, their blocks lifted,
// and the finding set aside so it is not fixed again.
func (e *Engine) Undo(ctx context.Context, batchID string, findingID int64) (Outcome, error) {
	var outcome Outcome
	rescan := map[int64]bool{}
	one := func(finding library.Finding) error {
		done, ok := undoable(finding)
		if !ok {
			outcome.keep(KeptNotUndoable)
			return nil
		}
		if done.With != 0 {
			// In a run its file's own finding brings both back.
			if findingID == 0 {
				return nil
			}
			main, err := e.Findings.Get(ctx, done.With)
			if err != nil {
				return fmt.Errorf("librarycheck: %w", err)
			}
			if done, ok = undoable(main); !ok || done.With != 0 {
				outcome.keep(KeptNotUndoable)
				return nil
			}
			finding = main
		}
		siblings, err := e.closedWith(ctx, finding)
		if err != nil {
			return err
		}
		if done.Moved {
			if e.Place == nil {
				outcome.keep(KeptNotRestored)
				return nil
			}
			if err := e.Place(ctx, finding.RootFolderID, finding.SubjectID, findings.IDs(finding.Evidence, findings.FactOldID)); err != nil {
				e.Logger.WarnContext(ctx, "move a file back", slog.Int64("finding_id", finding.ID), slog.Any("error", err))
				outcome.keep(KeptNotRestored)
				return nil
			}
		}
		if done.Tagged {
			restored, err := e.restoreTags(ctx, finding)
			if err != nil {
				return err
			}
			if !restored {
				outcome.keep(KeptNotRestored)
				return nil
			}
		}
		if !e.restore(ctx, finding.ID, done.Recycled) {
			outcome.keep(KeptNotRestored)
			return nil
		}
		e.unblock(ctx, done)
		if _, err := e.Findings.Move(ctx, finding.ID, findings.Fixed, findings.Dismissed, "", ""); err != nil {
			return err
		}
		if err := e.moveAll(ctx, siblings, findings.Fixed, findings.Dismissed, "", ""); err != nil {
			return err
		}
		if len(done.Recycled) > 0 {
			rescan[finding.RootFolderID] = true
		}
		outcome.Done += 1 + len(siblings)
		return nil
	}
	if findingID != 0 {
		finding, err := e.Findings.Get(ctx, findingID)
		if err != nil {
			return outcome, fmt.Errorf("librarycheck: %w", err)
		}
		if err := one(finding); err != nil {
			return outcome, err
		}
	} else if batchID != "" {
		after := int64(0)
		for {
			page, err := e.Findings.Batch(ctx, batchID, after, chunk)
			if err != nil {
				return outcome, err
			}
			for _, finding := range page {
				if err := one(finding); err != nil {
					return outcome, err
				}
			}
			if len(page) < chunk {
				break
			}
			after = page[len(page)-1].ID
		}
	}
	for root := range rescan {
		if e.Rescan != nil {
			if err := e.Rescan(ctx, root); err != nil {
				e.Logger.WarnContext(ctx, "rescan after undo", slog.Any("error", err))
			}
		}
	}
	return outcome, nil
}

func (e *Engine) restoreTags(ctx context.Context, finding library.Finding) (bool, error) {
	if e.Tagger == nil {
		return false, nil
	}
	return e.Tagger.Restore(ctx, finding.BatchID, finding.RootFolderID, finding.SubjectID)
}

// moveFile moves one file to the title a rescan read, the way a person placing it in Review would.
func (e *Engine) moveFile(ctx context.Context, batchID string, finding library.Finding) (string, error) {
	ids := findings.IDs(finding.Evidence, findings.FactNewID)
	if e.Place == nil || len(ids) == 0 {
		return KeptNotFixable, nil
	}
	if err := e.Place(ctx, finding.RootFolderID, finding.SubjectID, ids); err != nil {
		return "", err
	}
	_, err := e.Findings.Move(ctx, finding.ID, findings.Open, findings.Fixed, encode(resolution{By: byFix, Moved: true}), batchID)
	return "", err
}

// accept lets a held change through: the next read of the work applies it, so it is read at once.
func (e *Engine) accept(ctx context.Context, finding library.Finding) (string, error) {
	if e.Refresh == nil {
		return KeptNotFixable, nil
	}
	moved, err := e.Findings.Move(ctx, finding.ID, findings.Open, findings.Fixed, findings.Accepted, "")
	if err != nil {
		return "", err
	}
	if !moved {
		return KeptNotOpen, nil
	}
	if err := e.Refresh(ctx, finding.SubjectID); err != nil {
		_, moveErr := e.Findings.Move(context.WithoutCancel(ctx), finding.ID, findings.Fixed, findings.Open, "", "")
		return "", errors.Join(err, moveErr)
	}
	return "", nil
}
