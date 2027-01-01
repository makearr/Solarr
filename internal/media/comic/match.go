package comic

import (
	"context"
	"path"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Matcher is the comic type's IDENTIFY (plan/09 section 11): the series a unit's files are and, in place, which issues,
// volumes or chapters each file is, asked by an import and by a library scan.
type Matcher struct {
	Resolver Resolver
	FS       fsx.FS
	// read are the facts a scan already read from the archives, by relative path; nil opens each file asked about.
	read map[string]Facts
	// Recall is what corrections taught; the zero value recalls nothing.
	Recall batch.Recall
}

var _ batch.Matcher = Matcher{}

// MatchUnits implements batch.Matcher: the first file's embedded ids, name and folders, else the download's own name; in
// place also the numbers every file of the unit names, and each file's parts.
func (m Matcher) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	resolver := m.Resolver
	resolver.Threshold = request.Floor(resolver.Threshold)
	if resolver.Searched == nil {
		resolver.Searched = &SearchMemo{}
	}
	matches := make([]batch.UnitMatch, len(request.Units))
	batch.ResolveAll(ctx, request.Units, func(ctx context.Context, index int) {
		matches[index] = m.matchUnit(ctx, resolver, request, request.Units[index])
	})
	return m.Recall.Settle(ctx, request, matches, resolver.Threshold())
}

func (m Matcher) matchUnit(ctx context.Context, resolver Resolver, request batch.MatchRequest, unit inspect.Unit) batch.UnitMatch {
	files := comicFiles(unit)
	if len(files) == 0 {
		return batch.UnitMatch{}
	}
	// Each archive is opened once for the evidence, the numbers and the parts, not once for each.
	opened := make(map[string]Facts, len(files))
	factsOf := func(relPath string) Facts {
		if facts, seen := opened[relPath]; seen {
			return facts
		}
		facts := m.factsOf(ctx, request, relPath)
		opened[relPath] = facts
		return facts
	}
	ev := evidenceOfPath(files[0].RelPath, factsOf(files[0].RelPath))
	if request.InPlace {
		// A library folder's files are all read by the scan: the numbers they name tell one series from its namesakes.
		ev.Files = len(files)
		manga := isMangaKind(resolver.Service.kind(request.CategoryID))
		for _, file := range files {
			ev.Numbers = append(ev.Numbers, wholeNumbers(PartKeys(claimsOfPath(file.RelPath, factsOf(file.RelPath)), manga))...)
		}
	} else {
		// The issue numbers say which of one title's runs can hold the files.
		for _, file := range files {
			ev.Numbers = append(ev.Numbers, wholeNumbers(PartKeys(claimsOfPath(file.RelPath, factsOf(file.RelPath)), isMangaKind(resolver.Service.kind(request.CategoryID))))...)
		}
	}
	if !request.InPlace && (!namesASeries(ev.Series) || ev.Series == "." || ev.Series == "/") {
		// A download's own name is the weakest evidence, and a library root's name none.
		if extra := EvidenceOf(nil, downloadClaims(request.FolderName())...); extra.Series != "" {
			ev.Series = extra.Series
			if ev.Year == 0 {
				ev.Year = extra.Year
			}
			ev.Named = append(ev.Named, extra.Named...)
		}
	}
	workID, external, candidates, answered := resolver.Resolve(ctx, request.CategoryID, ev)
	match := m.Recall.Apply(ctx, request, unit, batch.UnitMatchOfResolved(workID, external, candidates).Lead(
		works.LeadRule(resolver.Categories, request.CategoryID, m.Resolver.Threshold, request)))
	if match.WorkID == 0 && match.External == nil && request.InPlace && answered && namesASeries(ev.Series) {
		local := model.ExternalID{Provider: ProviderLocalSeries, ExternalID: titleKey(ev.Series), Confidence: unverifiedConfidence}
		match.External, match.Title, match.Confidence = &local, ev.Series, local.Confidence
	}
	if !request.InPlace || match.WorkID < 0 {
		return match
	}
	manga := isMangaKind(resolver.Service.kind(request.CategoryID))
	match.Files = make(map[string]batch.FileMatch, len(files))
	for _, file := range files {
		keys := PartKeys(claimsOfPath(file.RelPath, factsOf(file.RelPath)), manga)
		if match.WorkID > 0 {
			keys = taughtKeys(ctx, m.Recall, request.CategoryID, match.WorkID, file.RelPath, manga, keys)
			if len(keys) == 0 {
				keys = m.Resolver.Service.collectedParts(ctx, request.CategoryID, match.WorkID, claimsOfPath(file.RelPath, factsOf(file.RelPath)))
			}
		}
		if m.Recall.RefusesFile(ctx, request, file.RelPath, match.WorkID) {
			keys = nil
		}
		match.Files[file.RelPath] = batch.FileMatch{Parts: keys, Unplaced: (match.WorkID == 0 && match.External == nil) || len(keys) == 0, Candidates: match.Candidates}
	}
	return match
}

// factsOf is what a file's archive holds: nothing for names alone, what the scan read, else the file opened.
func (m Matcher) factsOf(ctx context.Context, request batch.MatchRequest, relPath string) Facts {
	if request.NamesOnly {
		return Facts{}
	}
	if facts, read := m.read[relPath]; read || m.read != nil {
		return facts
	}
	facts, _ := Probe(ctx, m.FS, path.Join(request.SourcePath, relPath))
	return facts
}
