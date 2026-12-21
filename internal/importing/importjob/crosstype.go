package importjob

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// maxReadings bounds what one other type adds to a unit's pool.
const maxReadings = 3

// offerToOtherTypes asks the next best types, in turn and at secondOpinionFloor, for each unit its own type held below the
// threshold with no work; the first that resolves it takes the unit and its row (documentation/guide/importing.md).
func (j *Job) offerToOtherTypes(ctx context.Context, request importbatch.Request, group importGroup, ids []int64, result *importbatch.Result) {
	libraries := j.routableLibraries()
	for k, i := range group.members {
		decision := result.Decisions[k]
		if decision.Decision != library.UnitQueue || decision.WorkID != nil || result.Placements[k] != nil || decision.Confidence >= request.Threshold ||
			namesItsType(group.importer, request.Units[k]) {
			continue
		}
		floor := secondOpinionFloor(request.Threshold)
		others := fallbacks(j.importers, libraries, request.Units[k], group.mediaType, decision.Confidence > 0)
		if !j.takenBySureType(ctx, request, others, ids[i], floor, result, k) {
			j.weighReadings(ctx, request, group, others, ids[i], k, floor, result)
		}
	}
}

// askedOf is the request of one unit alone to another type's library.
func askedOf(request importbatch.Request, other routed, id int64, floor float64) importbatch.Request {
	asked := request
	asked.Units, asked.UnitIDs, asked.Names, asked.CategoryID, asked.Threshold = []inspect.Unit{other.unit}, []int64{id}, nil, *other.category, floor
	return asked
}

// takenBySureType gives the unit to the first other type that is sure of it on its own.
func (j *Job) takenBySureType(ctx context.Context, request importbatch.Request, others []routed, id int64, floor float64, result *importbatch.Result, k int) bool {
	for _, other := range others {
		if j.take(ctx, askedOf(request, other, id, floor), other, floor, result, k) {
			return true
		}
	}
	return false
}

// take moves the unit to another type's library when that type's answer takes it.
func (j *Job) take(ctx context.Context, asked importbatch.Request, other routed, floor float64, result *importbatch.Result, k int) bool {
	found, err := other.importer.ImportBatch(ctx, asked)
	if err != nil || len(found.Decisions) != 1 || !secondOpinionTakes(found.Decisions[0], found.Placements[0], floor) {
		return false
	}
	if err := j.sessions.SetUnitCategory(ctx, asked.UnitIDs[0], *other.category); err != nil {
		j.logger.Warn("import: could not move a unit to the library that identified it", slog.Int64("unit_id", asked.UnitIDs[0]), slog.Any("error", err))
		return false
	}
	result.Decisions[k], result.Placements[k] = found.Decisions[0], found.Placements[0]
	return true
}

// weighReadings pools what every asked type reads in a unit none was sure of, and places it as the type clearly ahead;
// else it stays held with all the readings, ranked.
func (j *Job) weighReadings(
	ctx context.Context, request importbatch.Request, group importGroup, others []routed, id int64, k int, floor float64, result *importbatch.Result,
) {
	own := request
	own.Units, own.UnitIDs, own.Names = []inspect.Unit{request.Units[k]}, []int64{id}, nil
	ownMatch := group.importer.MatchUnits(ctx, importbatch.MatchRequestOf(own, false))
	if len(ownMatch) != 1 || ownMatch[0].WorkID != 0 || ownMatch[0].External != nil {
		return
	}
	// sides[0] is the library's own type, the rest parallel to others.
	sides := [][]model.Identification{ownMatch[0].Candidates}
	read := [][]model.Identification{nil}
	for _, other := range others {
		matches := other.importer.MatchUnits(ctx, importbatch.MatchRequestOf(askedOf(request, other, id, floor), false))
		var candidates, readings []model.Identification
		if len(matches) == 1 {
			candidates, readings = matches[0].Candidates, readingsOf(other.mediaType, matches[0])
		}
		sides, read = append(sides, candidates), append(read, readings)
	}
	rivalsOf := func(side int) []model.Identification {
		var out []model.Identification
		if side != 0 {
			// The own type's candidates are a reading against the others.
			out = append(out, readingsOf(group.mediaType, importbatch.UnitMatch{Candidates: sides[0]})...)
		}
		for n := 1; n < len(read); n++ {
			if n != side {
				out = append(out, read[n]...)
			}
		}
		return out
	}
	all := rivalsOf(0)
	if len(all) == 0 {
		return
	}
	for side := range sides {
		rivals := rivalsOf(side)
		if _, ahead := (model.LeadRule{On: true, Rivals: rivals}).Pick(sides[side]); !ahead {
			continue
		}
		if side == 0 {
			own.Rivals = rivals
			found, err := group.importer.ImportBatch(ctx, own)
			if err == nil && len(found.Decisions) == 1 && found.Decisions[0].Decision != library.UnitQueue {
				result.Decisions[k], result.Placements[k] = found.Decisions[0], found.Placements[0]
				return
			}
			continue
		}
		asked := askedOf(request, others[side-1], id, floor)
		asked.Rivals = rivals
		if j.take(ctx, asked, others[side-1], floor, result, k) {
			return
		}
	}
	if len(sides[0]) > 0 {
		result.Decisions[k].CandidatesJSON = library.CandidatesJSON(model.RankReadings(sides[0], all))
	}
}

// readingsOf is a type's answer as readings for another type's pool: what it is sure of, else its best candidates. A
// reading keeps no id, so nothing can place it in a library of another type.
func readingsOf(mediaType string, match importbatch.UnitMatch) []model.Identification {
	reading := func(title, date string, precedence model.Precedence, fit model.Fit) model.Identification {
		evidence := []model.MatchEvidence{{Kind: model.EvidenceOtherType, Detail: mediaType}}
		if title != "" {
			evidence = append([]model.MatchEvidence{{Kind: "parse", Detail: title}}, evidence...)
		}
		if date != "" {
			evidence = append(evidence, model.MatchEvidence{Kind: "date", Detail: date})
		}
		return model.Identification{Strategy: model.EvidenceOtherType, Precedence: precedence, Confidence: fit.Score, Fit: &fit, Evidence: evidence}
	}
	if !match.ClearLead && (match.WorkID > 0 || match.External != nil) {
		title, date := match.Title, ""
		if external := match.External; external != nil {
			date = external.Date
			if title == "" {
				title = external.Title
			}
		}
		return []model.Identification{reading(title, date, model.PrecedenceSearched, model.Fit{Score: match.Confidence})}
	}
	var out []model.Identification
	for _, candidate := range match.Candidates {
		if candidate.Fit == nil || len(out) == maxReadings {
			continue
		}
		out = append(out, reading(candidate.Fit.Title, "", candidate.Precedence, *candidate.Fit))
	}
	return out
}

// Readings is what the other media types with a library read in one unit of a library of type own, as a library scan
// weighs its own answer against (batch.Readings).
func Readings(
	ctx context.Context, importers map[string]importbatch.Importer, libraries []Library, own, sourcePath string, unit inspect.Unit,
) []model.Identification {
	if namesItsType(importers[own], unit) {
		return nil
	}
	var out []model.Identification
	for _, other := range fallbacks(importers, libraries, unit, own, true) {
		matches := other.importer.MatchUnits(ctx, importbatch.MatchRequest{
			CategoryID: *other.category, SourcePath: sourcePath, Units: []inspect.Unit{other.unit}, Threshold: secondOpinionFloor(0),
		})
		if len(matches) == 1 {
			out = append(out, readingsOf(other.mediaType, matches[0])...)
		}
	}
	return out
}
