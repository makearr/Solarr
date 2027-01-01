package adult

import (
	"context"
	"path"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// Matcher is the adult type's IDENTIFY (plan/09 section 11): the scene or film a unit's largest video is, asked by an
// import and, in place, by a library scan.
type Matcher struct {
	Resolver Resolver
	FS       fsx.FS
	// Phashes reads the phashes the probe sweep took of a library's files; nil reads none.
	Phashes StashPhashes
	// Recall is what corrections taught; the zero value recalls nothing.
	Recall batch.Recall
}

// StashPhashes are the phashes of a root's files at some paths, by path.
type StashPhashes interface {
	StashPhashesAt(ctx context.Context, rootFolderID int64, relPaths []string) (map[string]uint64, error)
}

var _ batch.Matcher = Matcher{}

// resolveTogether is how many units are matched at once: a file waits on the providers far longer than it works, and
// each provider's own bucket sets the pace.
const resolveTogether = 8

// MatchUnits implements batch.Matcher: by the units' fingerprints first (asked once for the whole request), a library
// file also by its phash, then each file's studio, title and day; an import's unit last by its download's name.
func (m Matcher) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	resolver := m.Resolver
	resolver.Threshold = request.Floor(resolver.Threshold)
	files := make([]*inspect.File, len(request.Units))
	hashes := make([]string, len(request.Units))
	var days []Hint
	for index, unit := range request.Units {
		if files[index] = works.LargestFile(unit.Media); files[index] == nil {
			continue
		}
		hashes[index] = m.oshashOf(request, *files[index])
		if info, ok := parseadult.ParsePath(request.NameOf(files[index].RelPath)); ok && info.Date != "" {
			days = append(days, Hint{Title: info.Title, Date: info.Date})
		}
	}
	known := resolver.Service.ByFingerprints(ctx, request.CategoryID, hashes)
	phashes, nearPhash := m.phashesOf(ctx, request, files)
	resolver.Service.PrefetchDays(ctx, request.CategoryID, days)
	matches := make([]batch.UnitMatch, len(request.Units))
	// A unit that panics is left unmatched; the request goes on.
	parallel.Do(ctx, len(request.Units), resolveTogether, func(ctx context.Context, index int) error {
		if files[index] == nil {
			return nil
		}
		file := *files[index]
		info, parsed := parseadult.ParsePath(request.NameOf(file.RelPath))
		phash, hashed := phashes[file.RelPath]
		var workID int64
		var external *model.ExternalID
		var candidates []model.Identification
		if parsed || hashes[index] != "" || hashed {
			info.DurationSec = int(request.Scanned[file.RelPath].Probe.Measured.Duration.Seconds())
			var near []PhashHit
			if hashed {
				near = nearPhash[phash]
			}
			workID, external, candidates = resolver.ResolveKnown(ctx, request.CategoryID, info, hashes[index], known, near)
		}
		// A download's own name is the weakest evidence an import has; a library folder names no scene.
		if workID == 0 && external == nil && !request.InPlace {
			if release, ok := parseadult.ParseName(path.Base(path.Join(request.SourcePath, request.Units[index].Directory))); ok && (release.Date != "" || !releasename.FolderSaysNothing(release.Title)) {
				if found, foundExternal, more := resolver.Resolve(ctx, request.CategoryID, release, ""); found != 0 || foundExternal != nil || len(candidates) == 0 {
					workID, external, candidates = found, foundExternal, more
				}
			}
		}
		matches[index] = batch.UnitMatchOfResolved(workID, external, candidates).Lead(
			works.LeadRule(resolver.Categories, request.CategoryID, m.Resolver.Threshold, request))
		return nil
	})
	for index := range matches {
		matches[index] = m.Recall.Apply(ctx, request, request.Units[index], matches[index])
	}
	return m.Recall.Settle(ctx, request, matches, resolver.Threshold())
}

// oshashOf is the fingerprint of a unit's file: what a scan took, read now for an import, none by names alone.
func (m Matcher) oshashOf(request batch.MatchRequest, file inspect.File) string {
	if scanned, found := request.Scanned[file.RelPath]; found {
		return scanned.OSHash
	}
	if request.NamesOnly || request.InPlace {
		return ""
	}
	oshash, _ := library.OSHash(m.FS, path.Join(request.SourcePath, file.RelPath), file.SizeBytes)
	return oshash
}

// phashesOf reads the phashes the probe sweep took of a library's files (only files that waited unplaced have one) and
// asks the servers about them; the answers are keyed by phash, the phashes by path.
func (m Matcher) phashesOf(ctx context.Context, request batch.MatchRequest, files []*inspect.File) (map[string]uint64, map[uint64][]PhashHit) {
	if m.Phashes == nil || !request.InPlace || request.RootFolderID == 0 {
		return nil, nil
	}
	relPaths := make([]string, 0, len(files))
	for _, file := range files {
		if file != nil {
			relPaths = append(relPaths, file.RelPath)
		}
	}
	phashes, err := m.Phashes.StashPhashesAt(ctx, request.RootFolderID, relPaths)
	if err != nil || len(phashes) == 0 {
		return nil, nil
	}
	asked := make([]uint64, 0, len(phashes))
	for _, phash := range phashes {
		asked = append(asked, phash)
	}
	return phashes, m.Resolver.Service.ByPhashes(ctx, request.CategoryID, asked)
}
