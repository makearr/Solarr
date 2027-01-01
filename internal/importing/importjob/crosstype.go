package importjob

import (
	"cmp"
	"context"
	"log/slog"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// maxReadings bounds what one other type adds to a unit's pool, and a guess below minReadingFit adds nothing: it could
// never stand near a lead, and alone it would read as the file's only explanation.
const (
	maxReadings   = 3
	minReadingFit = 0.3
)

// settleHeld settles the units a group's own type held with no work. With move (Best match), another type sure of one at
// secondOpinionFloor takes it (documentation/guide/importing.md). Otherwise the other types' readings are pooled with the
// own type's candidates before the clear-lead rule places anything.
func (j *Job) settleHeld(ctx context.Context, request importbatch.Request, group importGroup, ids []int64, result *importbatch.Result, move bool) {
	if !move && !request.DeferLead {
		return
	}
	libraries := j.routableLibraries()
	for k, i := range group.members {
		decision := result.Decisions[k]
		if decision.Decision != library.UnitQueue || decision.WorkID != nil || result.Placements[k] != nil || decision.Confidence >= request.Threshold {
			continue
		}
		floor := secondOpinionFloor(request.Threshold)
		var others []routed
		// A unit naming its own type outright is read by no other: a namesake is not a reading.
		if !namesItsType(group.importer, request.Units[k]) {
			limit := maxFallbackTypes
			if decision.Confidence > 0 {
				limit = maxSecondOpinions
			}
			if move && j.takenBySureType(ctx, request, fallbacks(j.importers, libraries, request.Units[k], group.mediaType, limit), ids[i], floor, result, k) {
				continue
			}
			others = fallbacks(j.importers, libraries, request.Units[k], group.mediaType, everyType)
		}
		j.weighReadings(ctx, request, group, others, ids[i], k, floor, result, move)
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
	if err != nil || len(found.Decisions) != 1 || !found.NamedThenReleased(0) && !secondOpinionTakes(found.Decisions[0], found.Placements[0], floor) {
		return false
	}
	if err := j.sessions.SetUnitCategory(ctx, asked.UnitIDs[0], *other.category); err != nil {
		j.logger.Warn("import: could not move a unit to the library that identified it", slog.Int64("unit_id", asked.UnitIDs[0]), slog.Any("error", err))
		return false
	}
	result.Decisions[k], result.Placements[k] = found.Decisions[0], found.Placements[0]
	return true
}

// weighReadings pools what every other type reads in a held unit with the own type's candidates and places it as the
// type clearly ahead (another type only with move); else it stays held with all the readings, ranked.
func (j *Job) weighReadings(
	ctx context.Context, request importbatch.Request, group importGroup, others []routed, id int64, k int, floor float64,
	result *importbatch.Result, move bool,
) {
	own := request
	own.Units, own.UnitIDs, own.Names = []inspect.Unit{request.Units[k]}, []int64{id}, nil
	ownMatch := group.importer.MatchUnits(ctx, importbatch.MatchRequestOf(own, false))
	if len(ownMatch) != 1 || ownMatch[0].WorkID != 0 || ownMatch[0].External != nil {
		return
	}
	own.DeferLead = false
	// sides[0] is the library's own type, the rest parallel to others.
	sides := [][]model.Identification{ownMatch[0].Candidates}
	read := [][]model.Identification{nil}
	for _, other := range others {
		asked := askedOf(request, other, id, floor)
		asked.DeferLead = false
		matches := other.importer.MatchUnits(ctx, importbatch.MatchRequestOf(asked, false))
		var candidates, readings []model.Identification
		if len(matches) == 1 {
			candidates, readings = matches[0].Candidates, readingsOf(other.mediaType, j.titled(ctx, matches[0]))
			if namesakeType(group.importer, request.Units[k], other) {
				candidates, readings = asNamesakes(candidates), asNamesakes(readings)
			}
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
		// Nothing else reads it: the own type's lead stands as it was.
		if request.DeferLead {
			j.placeAsOwn(ctx, own, group, result, k)
		}
		return
	}
	for side := range sides {
		if side > 0 && !move {
			break
		}
		rivals := rivalsOf(side)
		if _, ahead := (model.LeadRule{On: true, Rivals: rivals}).Pick(sides[side]); !ahead {
			continue
		}
		if side == 0 {
			own.Rivals = rivals
			if j.placeAsOwn(ctx, own, group, result, k) {
				return
			}
			continue
		}
		asked := askedOf(request, others[side-1], id, floor)
		asked.Rivals, asked.DeferLead = rivals, false
		if j.take(ctx, asked, others[side-1], floor, result, k) {
			return
		}
	}
	// With nothing of its own type either, Review still shows what the others read and offers to send it there.
	result.Decisions[k].CandidatesJSON = library.CandidatesJSON(model.RankReadings(sides[0], all))
}

// titled is a match of a held work with the title the library holds it by.
func (j *Job) titled(ctx context.Context, match importbatch.UnitMatch) importbatch.UnitMatch {
	if match.Title == "" && match.External == nil && match.WorkID > 0 && j.workTitle != nil {
		match.Title, _ = j.workTitle(ctx, match.WorkID)
	}
	return match
}

// placeAsOwn asks the own type again, now that the pool is known, and keeps its answer where it settles the unit.
func (j *Job) placeAsOwn(ctx context.Context, own importbatch.Request, group importGroup, result *importbatch.Result, k int) bool {
	found, err := group.importer.ImportBatch(ctx, own)
	// A unit refused at placing says why; a released work is what tells it from one not identified.
	if err != nil || len(found.Decisions) != 1 || found.Decisions[0].Decision == library.UnitQueue && !found.NamedThenReleased(0) {
		return false
	}
	result.Decisions[k], result.Placements[k] = found.Decisions[0], found.Placements[0]
	return true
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
		if candidate.Fit == nil || candidate.Fit.Score < minReadingFit || len(out) == maxReadings {
			continue
		}
		out = append(out, reading(candidate.Fit.Title, candidate.Dated(), candidate.Precedence, *candidate.Fit))
	}
	return out
}

// contradictionShape is a work of a type the files' shape speaks against.
const contradictionShape = "shape"

// namesakeType says the files have a shape only their own type has and the other type claims nothing in them: a work it
// finds only shares the title, as a film named like a season's series does.
func namesakeType(own importbatch.Importer, unit inspect.Unit, other routed) bool {
	fitter, ok := own.(importbatch.Fitter)
	if !ok || fitter.Fit(unit) < importbatch.FitCertain {
		return false
	}
	claimant, ok := other.importer.(importbatch.Fitter)
	return ok && claimant.Fit(other.unit) == 0
}

// asNamesakes keeps the candidates to be chosen by hand at half their fit, where none can lead or hold up a lead.
func asNamesakes(candidates []model.Identification) []model.Identification {
	out := slices.Clone(candidates)
	for i := range out {
		fit := model.Fit{Score: out[i].Confidence}
		if out[i].Fit != nil {
			fit = *out[i].Fit
		}
		fit.Score /= 2
		fit.Contradiction = cmp.Or(fit.Contradiction, contradictionShape)
		out[i].Fit, out[i].Confidence, out[i].Precedence = &fit, fit.Score, model.PrecedenceSearched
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
	for _, other := range fallbacks(importers, libraries, unit, own, everyType) {
		matches := other.importer.MatchUnits(ctx, importbatch.MatchRequest{
			CategoryID: *other.category, SourcePath: sourcePath, Units: []inspect.Unit{other.unit}, Threshold: secondOpinionFloor(0),
		})
		if len(matches) == 1 {
			readings := readingsOf(other.mediaType, matches[0])
			if namesakeType(importers[own], unit, other) {
				readings = asNamesakes(readings)
			}
			out = append(out, readings...)
		}
	}
	return out
}
