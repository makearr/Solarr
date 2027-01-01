package tv

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Matcher is the TV type's IDENTIFY (plan/09 section 11): the series a unit's folder and files are and, asked in place
// by a library scan, the episodes each file is. An import asks it for the series and reads the episodes as it places.
type Matcher struct {
	Resolver Resolver
	FS       fsx.FS
	Clock    clock.Clock
	// Reader reads the series a library folder's files are already placed under, and a series' episodes.
	Reader library.SeriesReader
	// memory remembers the series of a library's folders across a scan's batches; nil remembers none.
	memory *FolderMemory
	// Recall is what corrections taught; the zero value recalls nothing.
	Recall batch.Recall
}

var _ batch.Matcher = Matcher{}

// NewMatcher builds the matcher with its memory of the series each library folder is.
func NewMatcher(matcher Matcher) Matcher {
	matcher.memory = &FolderMemory{}
	return matcher
}

// UnitOf is the unit a library scan matches a file with: its series folder, or for a loose file the series it names,
// since two side by side may be two series (one lookup per series, not per file).
func (m Matcher) UnitOf(_ int64, relPath string) string {
	if folder, _, nested := strings.Cut(relPath, "/"); nested {
		return folder
	}
	if info, ok := parsetv.Parse(relPath, m.Clock.Now()); ok && info.SeriesTitle != "" {
		return "/" + strings.ToLower(info.SeriesTitle)
	}
	return "/" + relPath
}

// MatchUnits implements batch.Matcher: the series from the folder and file names, the nfo beside them and, for a
// library's folder, the series its files are already placed under and what its media servers say; in place also each
// file's episodes, by number, then by title, tags or a sidecar.
func (m Matcher) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	resolver := m.Resolver
	resolver.Threshold = request.Floor(resolver.Threshold)
	if request.InPlace {
		resolver.Resolved = m.memory
	}
	matches := make([]batch.UnitMatch, len(request.Units))
	var shows map[int]*sharedShow
	if !request.InPlace {
		shows = m.unitsOfOneShow(request)
	}
	batch.ResolveAll(ctx, request.Units, func(ctx context.Context, index int) {
		if request.InPlace {
			matches[index] = m.matchInPlace(ctx, resolver, request, request.Units[index])
			return
		}
		unit := request.Units[index]
		folder := m.unitFolder(request.SourcePath, unit)
		// A season or specials folder is placed with the series folder above it, so the two share one memory and one nfo.
		own := path.Join(request.SourcePath, unit.Directory)
		above := own
		if seasonFolder.MatchString(path.Base(unit.Directory)) {
			above = path.Dir(own)
		}
		var named FolderGuess
		if !request.NamesOnly {
			if named = ShowNFOIDs(m.FS, own); named == (FolderGuess{}) && above != own {
				named = ShowNFOIDs(m.FS, above)
			}
		}
		named.Path = above
		relPaths, media := []string{firstMedia(unit)}, unit.Media
		resolve := func(ctx context.Context) resolvedShow {
			named.Runtime = typicalRuntime(request, media)
			id, external, candidates := resolver.ResolveFolder(ctx, request.CategoryID, folder, relPaths, named, relPathsOf(media)...)
			return resolvedShow{id: id, external: external, candidates: candidates}
		}
		var found resolvedShow
		if show := shows[index]; show != nil && named.TVDBID == 0 && named.TMDBID == 0 && named.IMDbID == "" {
			found = show.resolve(ctx, func(ctx context.Context) resolvedShow {
				// One lookup judged on every unit's files, so the units of one show never get different answers.
				folder, relPaths, media = show.folder, show.relPaths, show.media
				return resolve(ctx)
			})
		} else {
			found = resolve(ctx)
		}
		matches[index] = m.Recall.Apply(ctx, request, unit, batch.UnitMatchOfResolved(found.id, found.external, found.candidates).Lead(
			works.LeadRule(resolver.Categories, request.CategoryID, m.Resolver.Threshold, request)))
	})
	var held []int
	for index, match := range matches {
		if request.InPlace && match.WorkID == 0 && match.External == nil {
			held = append(held, index)
		}
	}
	matches = m.Recall.Settle(ctx, request, matches, resolver.Threshold())
	// A library's series folder placed by its neighbours still needs its files' episodes read.
	for _, index := range held {
		if matches[index].WorkID > 0 {
			matches[index] = m.MatchFiles(ctx, request, index, matches[index])
		}
	}
	return matches
}

// matchInPlace is one series folder of a library, or the loose files naming one series: the series, then each file's episodes.
func (m Matcher) matchInPlace(ctx context.Context, resolver Resolver, request batch.MatchRequest, unit inspect.Unit) batch.UnitMatch {
	if len(unit.Media) == 0 {
		return batch.UnitMatch{}
	}
	folder, _, nested := strings.Cut(unit.Media[0].RelPath, "/")
	if !nested {
		folder = ""
	}
	relPaths := make([]string, len(unit.Media))
	for n, file := range unit.Media {
		relPaths[n] = request.NameOf(file.RelPath)
	}
	var named FolderGuess
	if folder != "" {
		named = ShowNFOIDs(m.FS, path.Join(request.SourcePath, folder))
		named.Path = path.Join(request.SourcePath, folder)
		if named.TVDBID == 0 && named.TMDBID == 0 && named.IMDbID == "" {
			guess := resolver.Service.GuessByPath(ctx, request.CategoryID, named.Path)
			named.TVDBID, named.TMDBID, named.IMDbID = guess.TVDBID, guess.TMDBID, guess.IMDbID
			named.Suggested = true
		}
	}
	named.Runtime = typicalRuntime(request, unit.Media)
	var series int64
	var external *model.ExternalID
	var candidates []model.Identification
	// Files already placed under the folder name its series, which a directory of specials cannot show alone.
	if folder != "" {
		if held, found, err := m.Reader.WorkOfFolder(ctx, MediaType, request.RootFolderID, folder); err == nil && found {
			series = held
		}
	}
	if series == 0 {
		// Files named by their own titles stand in no folder that names anything.
		asked := folder
		if relPaths[0] != unit.Media[0].RelPath {
			asked = ""
		}
		series, external, candidates = resolver.ResolveFolder(ctx, request.CategoryID, asked, relPaths, named)
	}
	match := m.Recall.Apply(ctx, request, unit, batch.UnitMatchOfResolved(series, external, candidates).Lead(
		works.LeadRule(resolver.Categories, request.CategoryID, m.Resolver.Threshold, request)))
	if match.WorkID == ExcludedSeries || match.External != nil {
		// A series the library does not hold has no episodes to match the files to until ENSURE adds it (MatchFiles).
		return match
	}
	return m.matchFiles(ctx, resolver, request, unit, match)
}

var _ batch.FileMatcher = Matcher{}

// MatchFiles implements batch.FileMatcher: the files of a unit whose series ENSURE has now added.
func (m Matcher) MatchFiles(ctx context.Context, request batch.MatchRequest, index int, match batch.UnitMatch) batch.UnitMatch {
	resolver := m.Resolver
	resolver.Threshold = request.Floor(resolver.Threshold)
	return m.matchFiles(ctx, resolver, request, request.Units[index], match)
}

// matchFiles is the episodes each file of a unit covers, in the series the unit was matched to (0 for none).
func (m Matcher) matchFiles(ctx context.Context, resolver Resolver, request batch.MatchRequest, unit inspect.Unit, match batch.UnitMatch) batch.UnitMatch {
	series, candidates := match.WorkID, match.Candidates
	now := m.Clock.Now()
	look := secondLook{reader: m.Reader, categoryID: request.CategoryID, workID: series, now: now, fs: m.FS, root: request.SourcePath}
	match.Files = make(map[string]batch.FileMatch, len(unit.Media))
	look.placing = map[string]bool{}
	numbers := newNumbering(look.series(ctx).Episodes, now)
	// The library's own files are numbered as the library is, not as the scene releases them.
	numbers.scene = sceneNumbers{}
	var together bareUnit
	if series != 0 {
		relPaths, lengths := make([]string, len(unit.Media)), map[string]time.Duration{}
		for index, file := range unit.Media {
			relPaths[index], lengths[file.RelPath] = file.RelPath, request.Scanned[file.RelPath].Probe.Measured.Duration
		}
		folder := ""
		if !request.InPlace {
			folder = path.Base(path.Join(request.SourcePath, unit.Directory))
		}
		together = bareUnitOf(look.series(ctx), relPaths, lengths, folder, now)
	}
	for _, file := range unit.Media {
		probe := request.Scanned[file.RelPath].Probe
		name := request.NameOf(file.RelPath)
		info, ok := parsetv.ParsePath(name, now)
		keys := partKeys(info)
		moved, taught := []library.PartKey(nil), false
		if series != 0 && ok {
			moved, taught = learnedNumbers(ctx, m.Recall, request.CategoryID, series, info, look.series(ctx).Episodes, now)
		}
		if taught {
			keys = moved
		} else if series != 0 && ok {
			read, rivals := numbers.read(info, name, probe.Measured.Duration)
			// A number that names no season is what the unit's files say together, or a person's to say.
			if reading, others, applies := numbers.bare(together, info, name); applies {
				read, rivals = refKeys(reading), others
				if tagged := look.byTags(ctx, probe.Tags); len(tagged) > 0 {
					read, rivals = tagged, nil
				}
			}
			keys = look.byTitleOverNumber(ctx, file.RelPath, read)
			if rivals != nil && slices.Equal(keys, read) {
				match.Files[file.RelPath] = batch.FileMatch{Unplaced: true, Candidates: numbers.choices(look.series(ctx).IDs[ProviderTVDB], rivals)}
				continue
			}
		}
		if series != 0 && (!ok || len(keys) == 0) && model.AcceptsFolderMatch(model.FolderExactMatch, resolver.Threshold) {
			if keys = look.byTags(ctx, probe.Tags); len(keys) == 0 {
				keys = look.byTitle(ctx, file.RelPath, probe.Tags.First("title"), probe.Measured.Duration)
			}
			if len(keys) == 0 {
				keys = look.bySidecar(file.RelPath, now)
			}
		}
		for _, key := range keys {
			if series != 0 && key.MediaRef != "" {
				look.placing[key.MediaRef] = true
			}
		}
		duration := probe.Measured.Duration
		if m.Recall.RefusesFile(ctx, request, file.RelPath, series) {
			match.Files[file.RelPath] = batch.FileMatch{Unplaced: true, Candidates: candidates}
			continue
		}
		match.Files[file.RelPath] = batch.FileMatch{
			Parts: keys, Unplaced: series == 0 || len(keys) == 0, Candidates: candidates, Ignored: duration > 0 && duration < sampleRuntime,
		}
	}
	// A file the series has no episode for may be one numbered past its season's end: the person sees which.
	for relPath, file := range match.Files {
		// A file whose readings are to be picked between keeps those choices.
		if series == 0 || slices.ContainsFunc(file.Candidates, hasPartChoice) {
			continue
		}
		if continued, found := look.continued(ctx, relPath); found {
			file.Candidates = []model.Identification{continued}
			match.Files[relPath] = file
		}
	}
	return match
}

func hasPartChoice(candidate model.Identification) bool {
	return slices.ContainsFunc(candidate.Evidence, func(fact model.MatchEvidence) bool { return fact.Kind == model.EvidencePartChoice })
}

// unitFolder is the name a downloaded unit's series is looked up by: its own folder, the series folder above a season
// folder, and the file's own name when the unit lies loose in a folder that is no release name (a download folder
// holding several shows).
func (m Matcher) unitFolder(sourcePath string, unit inspect.Unit) string {
	folder := m.namingFolder(sourcePath, unit)
	if releasename.FolderSaysNothing(folder) {
		return ""
	}
	return folder
}

func (m Matcher) namingFolder(sourcePath string, unit inspect.Unit) string {
	folder := path.Base(sourcePath)
	if unit.Directory != "" {
		folder = path.Base(unit.Directory)
		if seasonFolder.MatchString(folder) {
			if parent := path.Dir(unit.Directory); parent != "." {
				return path.Base(parent)
			}
			folder = path.Base(sourcePath)
		}
		return folder
	}
	if looksLikeRelease(folder) {
		return folder
	}
	if info, ok := parsetv.Parse(path.Base(firstMedia(unit)), m.Clock.Now()); ok && info.SeriesTitle != "" {
		return ""
	}
	return folder
}

// keepsMonitoring says a library of the policy "none" keeps the monitoring of episodes its scan finds files of.
func keepsMonitoring(categories interface {
	Category(id int64) (settings.Category, bool)
}, categoryID int64) bool {
	category, found := categories.Category(categoryID)
	return found && category.TVMonitor == settings.TVMonitorNone
}
