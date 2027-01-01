package book

import (
	"context"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/natsort"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Matcher is a book format's IDENTIFY (plan/09 section 11): the book a unit is (an ebook's file, an audiobook's folder)
// or, in a library of shows, the show and episode each file is; asked by an import and, in place, by a library scan.
type Matcher struct {
	Resolver Resolver
	FS       fsx.FS
	// Tags reads an audiobook's tags a scan did not already read; nil leaves a folder to its name.
	Tags TagReader
	// episodes carries the episodes an import's match placed to the Place that follows, so one import places a unit once.
	episodes *resolvedEpisodes
	// Recall is what corrections taught; the zero value recalls nothing.
	Recall batch.Recall
}

var _ batch.Matcher = Matcher{}

func (m Matcher) format() Format { return m.Resolver.Service.Format }

// Readable says whether a scanned file is one to register: ffprobe reads no ebook; an audio file it cannot read is broken.
func (m Matcher) Readable(observed scan.Observed) bool {
	return observed.Probe.Err == nil || !m.format().IsAudio()
}

// UnitOf is the unit a library scan matches a file with: an audiobook's folder, else the file alone (an episode of a show too).
func (m Matcher) UnitOf(categoryID int64, relPath string) string {
	if m.format().ByFolder && !m.isEpisodeLibrary(categoryID) {
		return path.Dir(relPath)
	}
	return relPath
}

func (m Matcher) isEpisodeLibrary(categoryID int64) bool {
	if m.Resolver.Categories == nil {
		return false
	}
	category, found := m.Resolver.Categories.Category(categoryID)
	return found && isEpisodeLibrary(category)
}

// MatchUnits implements batch.Matcher: each book from its first file's author and title, what the file itself embeds
// and an audiobook's tags (none NamesOnly), a library file's ids also from its media servers; an import's unit last by
// its download's name. A library of shows places each file as an episode instead.
func (m Matcher) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	resolver := m.Resolver
	resolver.Threshold = request.Floor(resolver.Threshold)
	matches := make([]batch.UnitMatch, len(request.Units))
	if m.isEpisodeLibrary(request.CategoryID) {
		if request.InPlace {
			return m.matchEpisodesInPlace(ctx, request)
		}
		asked := batch.Request{CategoryID: request.CategoryID, SourcePath: request.SourcePath, Threshold: request.Threshold}
		batch.ResolveAll(ctx, request.Units, func(ctx context.Context, index int) {
			if files := bookFilesOf(m.format(), request.Units[index]); len(files) > 0 {
				matches[index] = m.showOf(ctx, asked, files)
			}
		})
		return matches
	}
	batch.ResolveAll(ctx, request.Units, func(ctx context.Context, index int) {
		matches[index] = m.matchBook(ctx, resolver, request, request.Units[index])
	})
	return m.Recall.Settle(ctx, request, matches, resolver.Threshold())
}

func (m Matcher) matchBook(ctx context.Context, resolver Resolver, request batch.MatchRequest, unit inspect.Unit) batch.UnitMatch {
	workID, external, candidates, read, answered := m.identifyBook(ctx, resolver, request, unit)
	match := m.Recall.Apply(ctx, request, unit, batch.UnitMatchOfResolved(workID, external, candidates).Lead(
		works.LeadRule(resolver.Categories, request.CategoryID, m.Resolver.Threshold, request)))
	if match.WorkID == 0 && match.External == nil && request.InPlace && answered {
		if local, title, ok := m.format().unverifiedOf(read); ok {
			match.External, match.Title, match.Confidence = &local, title, local.Confidence
		}
	}
	return match
}

// identifyBook is the book a unit is, with the name reading of its first file (the zero reading when none).
func (m Matcher) identifyBook(ctx context.Context, resolver Resolver, request batch.MatchRequest, unit inspect.Unit) (int64, *model.ExternalID, []model.Identification, parsebook.Info, bool) {
	files := bookFilesOf(m.format(), unit)
	if len(files) == 0 {
		return 0, nil, nil, parsebook.Info{}, true
	}
	var candidates []model.Identification
	var read parsebook.Info
	var unanswered bool
	if info, ok := m.format().Parse(files[0].RelPath); ok {
		if !request.NamesOnly {
			absolute := path.Join(request.SourcePath, files[0].RelPath)
			info = withEmbedded(ctx, m.FS, absolute, info)
			if tags, read := m.tagsOf(ctx, request, absolute, files[0].RelPath); read {
				info = withTags(info, tags)
			}
			info.RuntimeMs, info.RuntimePartial = m.runtimeOf(ctx, request, files)
			if info.ISBN == "" && info.ASIN == "" && request.InPlace {
				// A media server knows a library file by its path, never a download's.
				info.ISBN, info.ASIN = resolver.Service.IDsByPath(ctx, request.CategoryID, absolute)
			}
		}
		read = info
		workID, external, found, answered := resolver.Resolve(ctx, request.CategoryID, info)
		if workID != 0 || external != nil {
			return workID, external, nil, read, true
		}
		candidates, unanswered = found, !answered
	}
	// A download's own name is the weakest evidence an import has; a library folder is the book's own, read above.
	if !request.InPlace {
		folder := path.Base(path.Join(request.SourcePath, unit.Directory))
		if info, ok := parsebook.Parse(folder); ok && !releasename.FolderSaysNothing(folder) {
			info.RuntimeMs, info.RuntimePartial = read.RuntimeMs, read.RuntimePartial
			if workID, external, found, answered := resolver.Resolve(ctx, request.CategoryID, info); workID != 0 || external != nil || len(candidates) == 0 {
				return workID, external, found, read, answered && !unanswered
			}
		}
	}
	return 0, nil, candidates, read, !unanswered
}

// runtimeOf is how long an audiobook's files play together, zero when any length is unknown, and whether they are the
// files of one disc folder alone.
func (m Matcher) runtimeOf(ctx context.Context, request batch.MatchRequest, files []inspect.File) (int64, bool) {
	if !m.format().IsAudio() {
		return 0, false
	}
	var total time.Duration
	var unscanned []string
	for _, file := range files {
		if scanned, found := request.Scanned[file.RelPath]; found {
			if scanned.Probe.Measured.Duration <= 0 {
				return 0, false
			}
			total += scanned.Probe.Measured.Duration
		} else {
			unscanned = append(unscanned, path.Join(request.SourcePath, file.RelPath))
		}
	}
	if len(unscanned) > 0 {
		if m.Tags == nil {
			return 0, false
		}
		probes, err := m.Tags.ReadTags(ctx, unscanned)
		if err != nil || len(probes) != len(unscanned) {
			return 0, false
		}
		for _, probe := range probes {
			if probe.Err != nil || probe.Measured.Duration <= 0 {
				return 0, false
			}
			total += probe.Measured.Duration
		}
	}
	directory := path.Dir(files[0].RelPath)
	medium, _, disc := releasename.DiscFolder(path.Base(directory))
	oneDisc := disc && (medium == "cd" || medium == "disc" || medium == "disk") &&
		!slices.ContainsFunc(files, func(file inspect.File) bool { return path.Dir(file.RelPath) != directory })
	return total.Milliseconds(), oneDisc
}

// tagsOf is an audiobook file's tags: what a scan read, else read now; an ebook's are never read.
func (m Matcher) tagsOf(ctx context.Context, request batch.MatchRequest, absolute, relPath string) (mediatool.Tags, bool) {
	if !m.format().ByFolder {
		return nil, false
	}
	if scanned, found := request.Scanned[relPath]; found {
		return scanned.Probe.Tags, scanned.Probe.Err == nil
	}
	if m.Tags == nil {
		return nil, false
	}
	probes, err := m.Tags.ReadTags(ctx, []string{absolute})
	if err != nil || len(probes) != 1 || probes[0].Err != nil {
		return nil, false
	}
	return probes[0].Tags, true
}

// matchEpisodesInPlace places each file of a library of shows as an episode of its own: the folder is the show, not the book.
func (m Matcher) matchEpisodesInPlace(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	var files []EpisodeFile
	var unitOf []int
	for index, unit := range request.Units {
		for _, file := range unit.Media {
			scanned := request.Scanned[file.RelPath]
			files = append(files, EpisodeFile{RelPath: file.RelPath, Tags: scanned.Probe.Tags, Seconds: scanned.Probe.Measured.Duration.Seconds(), Readable: scanned.Probe.Err == nil})
			unitOf = append(unitOf, index)
		}
	}
	known := func(ctx context.Context, folder string) (map[string]string, error) {
		return m.Resolver.Service.Reader.FolderFileTitles(ctx, request.RootFolderID, folder)
	}
	matches := make([]batch.UnitMatch, len(request.Units))
	for at, one := range m.Resolver.PlaceEpisodes(ctx, request.CategoryID, files, 0, known) {
		if one.WorkID == 0 {
			continue
		}
		match := &matches[unitOf[at]]
		match.WorkID, match.Confidence = one.WorkID, 1
		if one.WorkID > 0 {
			if match.Files == nil {
				match.Files = map[string]batch.FileMatch{}
			}
			match.Files[files[at].RelPath] = batch.FileMatch{Parts: []library.PartKey{{MediaRef: one.Ref}}}
		}
	}
	return matches
}

// bookFilesOf are the unit's files of the format, in the order their names sort as chapters ("2" before "10").
func bookFilesOf(format Format, unit inspect.Unit) []inspect.File {
	var files []inspect.File
	for _, file := range unit.Media {
		if format.Includes(file.RelPath) {
			files = append(files, file)
		}
	}
	slices.SortStableFunc(files, func(a, b inspect.File) int { return natsort.Compare(a.RelPath, b.RelPath) })
	return files
}
