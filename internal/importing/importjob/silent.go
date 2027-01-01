package importjob

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// explain adds to a unit's decision what identifying it found out beside the match.
func explain(heard *importbatch.Heard, unit inspect.Unit, decision *library.UnitDecision) {
	markSilent(heard, unit, decision)
	said, ok := heard.Corrected(unit)
	if !ok || decision.Reason != "" && decision.Reason != importbatch.ReasonPreview {
		return
	}
	decision.Reason = library.UnitReasonLearned
	if decision.CandidatesJSON == "" {
		decision.CandidatesJSON = library.CandidatesJSON([]model.Identification{said})
	}
}

// markSilent names the source a held, unidentified unit heard nothing from, so it is matched again instead of reading as
// "nothing found".
func markSilent(heard *importbatch.Heard, unit inspect.Unit, decision *library.UnitDecision) {
	if decision.Decision != library.UnitQueue || decision.WorkID != nil || decision.Reason == importbatch.ReasonPreview {
		return
	}
	if silence, silent := heard.Silent(unit); silent {
		decision.Reason = library.SilentReason(silence.Source, silence.Until)
	}
}

// rematch matches again the units a source did not answer for, once the time it named has passed: one batch per
// session and library, so units of one series cost one lookup.
func (j *Job) rematch(ctx context.Context, committer ManualCommitter) error {
	type key struct{ session, category int64 }
	due := map[key][]library.Unit{}
	var order []key
	var afterID int64
	for {
		waiting, err := j.sessions.SilentUnits(ctx, afterID, retryPageSize)
		if err != nil {
			return err
		}
		for _, silent := range waiting {
			if _, until, ok := library.ParseSilentReason(silent.Reason); !ok || until.After(j.clock.Now()) {
				continue
			}
			unit, err := j.sessions.GetUnit(ctx, silent.ID)
			if err != nil {
				return err
			}
			if unit.CategoryID == nil {
				session, err := j.sessions.Get(ctx, unit.SessionID)
				if err != nil {
					return err
				}
				unit.CategoryID = session.CategoryID
			}
			if unit.CategoryID == nil {
				continue
			}
			k := key{unit.SessionID, *unit.CategoryID}
			if len(due[k]) == 0 {
				order = append(order, k)
			}
			due[k] = append(due[k], unit)
		}
		if len(waiting) < retryPageSize {
			break
		}
		afterID = waiting[len(waiting)-1].ID
	}
	for _, k := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := j.rematchBatch(ctx, committer, k.session, k.category, due[k]); err != nil {
			j.logger.Warn("match held units again", slog.Int64("session_id", k.session), slog.Any("error", err))
		}
	}
	return nil
}

// stillSilent says a unit still waits for its source: anything a person decided since leaves it alone.
func (j *Job) stillSilent(ctx context.Context, unitID int64) (bool, error) {
	unit, err := j.sessions.GetUnit(ctx, unitID)
	if err != nil {
		return false, err
	}
	_, _, silent := library.ParseSilentReason(unit.Reason)
	return silent && unit.Decision == library.UnitQueue, nil
}

func (j *Job) rematchBatch(ctx context.Context, committer ManualCommitter, sessionID, categoryID int64, units []library.Unit) error {
	session, err := j.sessions.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	// A dismissed or reverted import is a person's answer.
	if session.State != library.ImportDone || session.DismissedAt != nil || session.Preview {
		return nil
	}
	importer, mediaType := j.importerFor(&categoryID)
	if importer == nil {
		return nil
	}
	root, own := unitsRoot(j.fsys, session.SourcePath)
	request := importbatch.Request{
		SessionID: sessionID, AcquisitionID: session.AcquisitionID, SourcePath: root, Loose: own != nil,
		Threshold: session.Threshold, ReleaseTitle: j.releases.titleOf(ctx, session.AcquisitionID),
		Unknown: j.unknownFor(Payload{Origin: session.Origin}), CategoryID: categoryID,
	}
	if err := j.journal.Ready(ctx, session.SourcePath); err != nil {
		return err
	}
	var waiting []library.Unit
	group := importGroup{mediaType: mediaType, importer: importer, category: &categoryID}
	var ids []int64
	for _, unit := range units {
		walked, err := committer.rewalk(ctx, session, unit, importer)
		if errors.Is(err, ErrUnitChanged) {
			// Its files are no longer what was held, so there is nothing to match again.
			if err := j.sessions.SetUnitDecisions(ctx, sessionID, []library.UnitDecision{heldAs(unit, err.Error())}); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		group.members = append(group.members, len(request.Units))
		request.Units = append(request.Units, walked)
		request.UnitIDs = append(request.UnitIDs, unit.ID)
		ids = append(ids, unit.ID)
		waiting = append(waiting, unit)
	}
	if len(waiting) == 0 {
		return nil
	}
	if j.target != nil && session.AcquisitionID != nil {
		request.Target = j.target(ctx, *session.AcquisitionID)
	}
	bestMatch := session.CategoryID == nil
	if bestMatch {
		request.Route = j.routeByRules(mediaType, categoryID)
	}
	request.DeferLead = slices.ContainsFunc(j.routableLibraries(), func(library Library) bool { return library.MediaType != mediaType })
	placing, heard := importbatch.Listen(j.judged(ctx, request))
	placing, run, err := j.journal.Begin(placing)
	if err != nil {
		return err
	}
	defer run.End(ctx)
	result, err := importer.ImportBatch(placing, request)
	if err != nil {
		return fmt.Errorf("import batch: %w", err)
	}
	j.settleHeld(placing, request, group, ids, &result, bestMatch)
	origin := j.releases.originOf(ctx, importer, session.AcquisitionID, nameOfSource(session.SourcePath, own != nil))
	var decisions []library.UnitDecision
	placed := 0
	for k, unit := range waiting {
		decision := result.Decisions[k]
		explain(heard, request.Units[k], &decision)
		if result.Placements[k] != nil {
			placement := *result.Placements[k]
			placement.Release = origin
			decision.Placed = &placement
			placed++
		} else if still, err := j.stillSilent(ctx, unit.ID); err != nil {
			return err
		} else if !still {
			continue
		}
		decisions = append(decisions, decision)
	}
	if err := j.sessions.SetUnitDecisions(run.Recording(ctx), sessionID, decisions); err != nil {
		return fmt.Errorf("record decisions: %w", err)
	}
	for k, unit := range waiting {
		if result.Placements[k] == nil || unit.PackID == nil {
			continue
		}
		if err := committer.packs.ResolveItem(ctx, unit.ID, result.Placements[k].WorkID, result.Placements[k].EditionID); err != nil {
			return fmt.Errorf("resolve pack item for unit %d: %w", unit.ID, err)
		}
	}
	if placed > 0 {
		j.notifyCommitted(ctx, sessionID)
	}
	return nil
}

// heldAs is unit held for a person, saying why.
func heldAs(unit library.Unit, reason string) library.UnitDecision {
	return library.UnitDecision{
		UnitID: unit.ID, Decision: library.UnitQueue, Confidence: unit.Confidence,
		CandidatesJSON: unit.CandidatesJSON, Reason: reason,
	}
}
