package movie

import (
	"context"
	"path"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Matcher is the movie type's IDENTIFY (plan/09 section 11): the film a unit's largest video is, asked by an import and,
// in place, by a library scan.
type Matcher struct {
	Resolver Resolver
	FS       fsx.FS
	Clock    clock.Clock
}

var _ batch.Matcher = Matcher{}

// MatchUnits implements batch.Matcher: the file's title and year, its length where a scan measured it, the ids an nfo
// beside it names (a library file's also by its media servers), and its folder's name when the file's own finds nothing.
func (m Matcher) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	resolver := m.Resolver
	resolver.Threshold = request.Floor(resolver.Threshold)
	matches := make([]batch.UnitMatch, len(request.Units))
	batch.ResolveAll(ctx, len(request.Units), func(ctx context.Context, index int) {
		matches[index] = batch.UnitMatchOfResolved(m.matchUnit(ctx, resolver, request, request.Units[index])).Lead(
			works.LeadRule(resolver.Categories, request.CategoryID, m.Resolver.Threshold, request.Threshold, request.Rivals))
	})
	return matches
}

func (m Matcher) matchUnit(ctx context.Context, resolver Resolver, request batch.MatchRequest, unit inspect.Unit) (int64, *model.ExternalID, []model.Identification) {
	file := works.LargestFile(unit.Media)
	if file == nil {
		return 0, nil, nil
	}
	year := m.Clock.Now().Year()
	info, ok := parsemovie.ParsePathAt(file.RelPath, year)
	if !ok {
		return 0, nil, nil
	}
	var named IDs
	if !request.NamesOnly {
		absolute := path.Join(request.SourcePath, file.RelPath)
		info.DurationSec = int(request.Scanned[file.RelPath].Probe.Measured.Duration.Seconds())
		named = NFOIDs(m.FS, absolute)
		if named == (IDs{}) && request.InPlace {
			// A media server knows a library file by its path, never a download's.
			named = resolver.Service.IDsByPath(ctx, request.CategoryID, absolute, info.Year)
		}
	}
	workID, external, candidates := resolver.Resolve(ctx, request.CategoryID, info, named)
	if folderInfo, found := parsemovie.ParseFolderAt(file.RelPath, year); workID == 0 && external == nil && found && folderInfo.Title != "" && (folderInfo.Year != info.Year || folderInfo.Title != info.Title) {
		// A file named after another year or spelling than its folder ("The Xbsebbxog Zxkuketjaz (2025)" in "... (2018)").
		folderInfo.DurationSec = info.DurationSec
		if foundID, foundExternal, more := resolver.Resolve(ctx, request.CategoryID, folderInfo, named); foundID != 0 || foundExternal != nil {
			workID, external = foundID, foundExternal
		} else if len(candidates) == 0 {
			candidates = more
		}
	}
	return workID, external, candidates
}
