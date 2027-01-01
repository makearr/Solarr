package movie

import (
	"context"
	"path"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
	"github.com/makearr/Solarr/internal/identify/releasename"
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
	// Recall is what corrections taught; the zero value recalls nothing.
	Recall batch.Recall
}

var _ batch.Matcher = Matcher{}

// MatchUnits implements batch.Matcher: the file's title and year, its length where a scan measured it, the ids an nfo
// beside it names (a library file's also by its media servers), and its folder's name when the file's own finds nothing.
func (m Matcher) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	resolver := m.Resolver
	resolver.Threshold = request.Floor(resolver.Threshold)
	matches := make([]batch.UnitMatch, len(request.Units))
	batch.ResolveAll(ctx, request.Units, func(ctx context.Context, index int) {
		matches[index] = m.Recall.Apply(ctx, request, request.Units[index], batch.UnitMatchOfResolved(m.matchUnit(ctx, resolver, request, request.Units[index])).Lead(
			works.LeadRule(resolver.Categories, request.CategoryID, m.Resolver.Threshold, request)))
	})
	return m.Recall.Settle(ctx, request, matches, resolver.Threshold())
}

func (m Matcher) matchUnit(ctx context.Context, resolver Resolver, request batch.MatchRequest, unit inspect.Unit) (int64, *model.ExternalID, []model.Identification) {
	file := works.LargestFile(unit.Media)
	if file == nil {
		return 0, nil, nil
	}
	year := m.Clock.Now().Year()
	info, ok := parsemovie.ParsePathAt(request.NameOf(file.RelPath), year)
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
	if folderInfo, found := parsemovie.ParseFolderAt(file.RelPath, year); workID == 0 && external == nil && found && folderMayName(folderInfo, info) {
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

// folderMayName says a film's folder is worth asking after its file found nothing: a dated folder always, an undated
// one only for a file whose own name is not a title and a year, and never a name that only sorts files.
func folderMayName(folder, file parsemovie.Info) bool {
	if folder.Title == "" || folder.Year == file.Year && folder.Title == file.Title {
		return false
	}
	return folder.Year != 0 || !releasename.FolderSaysNothing(folder.Title) && (file.Year == 0 || len(strings.Fields(file.Title)) < 2)
}

var _ works.TargetChecker = Matcher{}

// OtherThan implements works.TargetChecker. Only a file that names a title and a year of its own is held against the
// wanted film, and only an exact hit answers: a name that says less, or that no provider knows, proves nothing.
func (m Matcher) OtherThan(ctx context.Context, request batch.MatchRequest, unit inspect.Unit, wanted int64) (batch.UnitMatch, bool) {
	file := works.LargestFile(unit.Media)
	if file == nil {
		return batch.UnitMatch{}, false
	}
	info, ok := parsemovie.ParsePathAt(file.RelPath, m.Clock.Now().Year())
	if !ok || info.Title == "" || info.Year == 0 {
		return batch.UnitMatch{}, false
	}
	wantedIDs, err := m.Resolver.Reader.ProviderIDs(ctx, wanted)
	if err != nil {
		return batch.UnitMatch{}, false
	}
	// An nfo or a name that carries the wanted film's own id settles it, whatever the title says.
	tmdbID, _ := strconv.ParseInt(wantedIDs[ProviderTMDB], 10, 64)
	for _, ids := range []IDs{{TMDB: info.TMDB, IMDb: info.IMDb}, NFOIDs(m.FS, path.Join(request.SourcePath, file.RelPath))} {
		if (ids.TMDB != 0 && ids.TMDB == tmdbID) || (ids.IMDb != "" && ids.IMDb == wantedIDs[ProviderIMDb]) {
			return batch.UnitMatch{}, false
		}
	}
	resolver := m.Resolver
	resolver.Threshold = func() float64 { return model.FolderExactMatch }
	workID, external, _ := resolver.Resolve(ctx, request.CategoryID, info, IDs{})
	switch {
	case workID > 0 && workID != wanted:
		return batch.UnitMatchOfResolved(workID, nil, nil), true
	// A wanted film without an id at that provider may be the very one found.
	case workID == 0 && external != nil && wantedIDs[external.Provider] != "" && wantedIDs[external.Provider] != external.ExternalID:
		return batch.UnitMatchOfResolved(0, external, nil), true
	}
	return batch.UnitMatch{}, false
}
