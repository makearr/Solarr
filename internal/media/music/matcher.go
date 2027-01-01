package music

import (
	"context"
	"log/slog"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// MatcherConfig is what music's identification asks; each lookup adds its rung when set, none is required.
type MatcherConfig struct {
	// Search adds ADR-24's parse strategy for files their embedded MBIDs cannot answer.
	Search Searcher
	// Servers names a file by the ids a media server holds of its album folder, before any search (in place only).
	Servers ServerAsker
	// Albums matches a folder's files together against whole tracklists.
	Albums AlbumLookup
	// Fingerprints and AcoustID together add ADR-29's fingerprint rung (D12); either nil leaves it out.
	Fingerprints Fingerprinter
	AcoustID     AcoustIDLookup
	// Tracks identifies a file on its own when its folder settles as no album (in place only).
	Tracks TrackLookup
	// Chain tunes RunChain; the zero value takes the package defaults.
	Chain model.ChainConfig
	// Threshold is the configured identification threshold, read per batch; nil keeps Chain's AmbiguityThreshold.
	Threshold func() float64
	// Categories gives a library's clear-lead switch; nil leaves it on.
	Categories works.CategoryReader
	Logger     *slog.Logger
	// Recall is what corrections taught; the zero value recalls nothing.
	Recall batch.Recall
}

// Matcher is music's IDENTIFY, the one the import and the library scan both ask (plan/09 section 11): the import's
// unit chain and album refiner, and in place the same rungs per file with the scan's own (media server, single
// tracks, folder siblings).
type Matcher struct {
	search       Searcher
	servers      ServerAsker
	albums       AlbumLookup
	fingerprints Fingerprinter
	acoustID     AcoustIDLookup
	tracks       TrackLookup
	chain        model.ChainConfig
	threshold    func() float64
	categories   works.CategoryReader
	logger       *slog.Logger
	// videos, kindOf and videoReads are set by the Consumer that scans video files as units: what names a video, a
	// library's kind, and what the match read of each video for its after-record step.
	videos     VideoLookup
	kindOf     func(categoryID int64) string
	videoReads *works.PendingAdds[videoRead]
	// Recall is what corrections taught; the zero value recalls nothing.
	Recall batch.Recall
}

var _ batch.Matcher = Matcher{}

// NewMatcher builds one.
func NewMatcher(config MatcherConfig) Matcher {
	chain := config.Chain
	if chain.AcceptThreshold == 0 && chain.AmbiguityThreshold == 0 {
		chain = model.ChainConfig{AcceptThreshold: DefaultAcceptThreshold, AmbiguityThreshold: DefaultAmbiguityThreshold}
	}
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Matcher{
		search: config.Search, servers: config.Servers, albums: config.Albums, fingerprints: config.Fingerprints,
		acoustID: config.AcoustID, tracks: config.Tracks, chain: chain, threshold: config.Threshold, categories: config.Categories, logger: logger, Recall: config.Recall,
	}
}

// UnitOf is the unit a library scan matches a file with: its album folder, and a video alone, since it is no track of it.
func (Matcher) UnitOf(_ int64, relPath string) string {
	if IsVideoFile(relPath) {
		return relPath
	}
	return path.Dir(relPath)
}

// inPlaceRequest is one unit of a library scan: a folder's registered files, as the scan read them.
type inPlaceRequest struct {
	categoryID     int64
	root           settings.RootFolder
	observed       []scan.Observed
	mediaObjectIDs []int64
	at             int64
	// said is a person's earlier correction of these names, nil for none.
	said *learned.Rule
	// beside is the release group the neighbouring folders point at, nil for none.
	beside *model.ExternalID
}

// matchInPlace identifies a unit of the library's own files in passes: embedded MBIDs, the media server, whole-album
// matching, text search, fingerprints, single tracks and folder siblings.
func (m Matcher) matchInPlace(ctx context.Context, request inPlaceRequest) *batchResult {
	ctx = musicbrainz.ForLibrary(ctx, request.categoryID)
	root := request.root
	tags := tagSourceFor(root, request.observed)
	passes := passIdentifiers{embedded: []model.Identifier{NewMBIDIdentifier(tags)}}
	if m.servers != nil && request.categoryID != 0 {
		passes.server = []model.Identifier{NewServerIdentifier(m.servers, request.categoryID, func(relPath string) string { return path.Join(root.Path, relPath) })}
	}
	if m.search != nil {
		passes.search = []model.Identifier{NewSearchIdentifier(SearchIdentifierConfig{Tags: tags, Search: m.search})}
	}
	if m.fingerprints != nil && m.acoustID != nil {
		passes.fingerprint = []model.Identifier{NewAcoustIDIdentifier(AcoustIDIdentifierConfig{
			Fingerprints: m.fingerprints, Lookup: m.acoustID,
			Absolute: func(relPath string) string { return path.Join(root.Path, relPath) },
		})}
	}
	return m.identifyBatch(ctx, request, passes)
}

// MatchUnits implements batch.Matcher. NamesOnly is the album each unit's folder names; InPlace each unit's files as
// the scan read them (request.Scanned), per file; else each unit as the import identifies one, from request.Scanned.
func (m Matcher) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	switch {
	case request.NamesOnly:
		return m.matchNames(ctx, request)
	case request.InPlace:
		return m.matchUnitsInPlace(ctx, request)
	}
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	var relPaths []string
	var probes []mediatool.Probe
	for _, unit := range request.Units {
		for _, file := range unit.Media {
			relPaths = append(relPaths, file.RelPath)
			probes = append(probes, scannedProbe(request, file.RelPath))
		}
	}
	tags := UnitTagSourceFor(request.SourcePath, probes)
	threshold := max(m.chainConfig().AmbiguityThreshold, request.Threshold)
	cfg := model.ChainConfig{
		AcceptThreshold: max(DefaultAcceptThreshold, threshold), AmbiguityThreshold: threshold,
		Lead: works.LeadRule(m.categories, request.CategoryID, m.threshold, batch.MatchRequest{Threshold: request.Threshold}),
	}
	identifiers := m.identifiers(request.SourcePath, tags)
	refine := m.recalled(request.CategoryID, request.SourcePath, m.albumRefiner(request.SourcePath, relPaths, probes, cfg.AmbiguityThreshold, nil))
	matches := make([]batch.UnitMatch, len(request.Units))
	batch.ResolveAll(ctx, request.Units, func(ctx context.Context, index int) {
		decision, result, _ := identifyUnit(ctx, 0, request.Units[index], identifiers, cfg, refine)
		matches[index] = unitMatchOf(decision, result)
	})
	return matches
}

// scannedProbe is what the caller read of a file, its path the absolute one tag lookups key on.
func scannedProbe(request batch.MatchRequest, relPath string) mediatool.Probe {
	probe := request.Scanned[relPath].Probe
	probe.Path = path.Join(request.SourcePath, relPath)
	return probe
}

// unitMatchOf is a unit's decision as the batch contract carries it.
func unitMatchOf(decision library.UnitDecision, result model.ChainResult) batch.UnitMatch {
	match := batch.UnitMatch{Confidence: decision.Confidence, Candidates: result.Candidates}
	if best := result.Best; best != nil && best.ExternalID != nil {
		match.External, match.Title = best.ExternalID, nameMatchTitle(*best)
		match.ClearLead = slices.ContainsFunc(best.Evidence, func(fact model.MatchEvidence) bool { return fact.Kind == model.EvidenceClearLead })
	}
	return match
}

// matchUnitsInPlace answers each unit by its files: the album every identified file is on, and per file what waits.
func (m Matcher) matchUnitsInPlace(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	root := settings.RootFolder{ID: request.RootFolderID, Path: request.SourcePath}
	questions := make([]inPlaceRequest, len(request.Units))
	for index, unit := range request.Units {
		if isVideoUnit(unit) {
			matches[index] = m.matchVideoUnit(ctx, request, unit)
			continue
		}
		observed := make([]scan.Observed, len(unit.Media))
		for i, file := range unit.Media {
			observed[i] = scan.Observed{
				File:  scan.Found{RelPath: file.RelPath, SizeBytes: file.SizeBytes, ModTime: file.ModTime},
				Probe: scannedProbe(request, file.RelPath),
			}
		}
		rules := m.Recall.Matching(ctx, request, unit)
		asked := inPlaceRequest{
			categoryID: request.CategoryID, root: root, observed: observed, mediaObjectIDs: make([]int64, len(observed)),
		}
		if said, ok := batch.Said(rules); ok && said.Provider == ProviderReleaseGroup && said.ExternalID != "" {
			asked.said = &said
		}
		questions[index] = asked
		out := m.matchInPlace(ctx, asked)
		if asked.said != nil && out.usedRule() {
			m.Recall.Count(ctx, asked.said.ID)
			batch.NoteCorrected(ctx, unit, model.Identification{
				Strategy: batch.EvidenceLearned, Precedence: model.PrecedenceAsserted, Confidence: batch.SaidConfidence(*asked.said),
				ExternalID: &model.ExternalID{Provider: asked.said.Provider, ExternalID: asked.said.ExternalID, Title: asked.said.Title},
			})
		}
		matches[index] = withoutRefused(out.unitMatch(), rules)
	}
	m.settleBeside(ctx, request, questions, matches)
	return matches
}

// unitMatch is a unit's per-file outcome as the batch contract carries it: each linked file with its work and track,
// each queued file with its candidates, every file with its passes. The unit is identified when every file resolved to
// one album.
func (r *batchResult) unitMatch() batch.UnitMatch {
	match := batch.UnitMatch{Files: map[string]batch.FileMatch{}}
	queued := make(map[int][]model.Identification, len(r.queuedIndexes))
	for i, index := range r.queuedIndexes {
		queued[index] = r.queued[i].Candidates
	}
	linked := make(map[int]int, len(r.linkIndexes))
	// A work is created from the first link naming it, so every file names it so: the order the core links them in is free.
	first := map[string]library.WorkLink{}
	for k, index := range r.linkIndexes {
		linked[index] = k
		key := r.links[k].Provider + "\x00" + r.links[k].ExternalID
		if _, seen := first[key]; !seen {
			first[key] = r.links[k]
		}
	}
	identified := 0
	for index, observed := range r.observed {
		outcome, decided := r.outcomes[index]
		file := batch.FileMatch{Passes: r.passes[index], Retry: r.unanswered[index] || !decided}
		if k, found := linked[index]; found {
			link := r.links[k]
			named := first[link.Provider+"\x00"+link.ExternalID]
			// The artist is named only for a folder nothing identified, whose album is unverified.
			file.Work = &batch.FileWork{
				External: model.ExternalID{Provider: link.Provider, ExternalID: link.ExternalID, Confidence: named.Confidence},
				Work:     named.Work, Edition: link.Edition, Lead: r.unverifiedArtist,
			}
			file.Claim = partClaim(r.trackFiles[k])
		}
		if candidates, waits := queued[index]; waits {
			file.Unplaced, file.Candidates = true, candidates
		}
		if outcome == library.AttemptIdentified {
			identified++
		} else {
			match.Candidates = append(match.Candidates, queued[index]...)
		}
		match.Files[observed.File.RelPath] = file
	}
	match.Candidates = model.MergeIdentifications(match.Candidates)
	match.Confidence = batch.BestConfidence(match.Candidates)
	if sole, agreed := soleSiblingIdentity(r.links); agreed && sole.Provider == ProviderReleaseGroup && identified == len(r.observed) {
		match.External = &model.ExternalID{Provider: sole.Provider, ExternalID: sole.ExternalID, Confidence: sole.Confidence}
		match.Title, match.Confidence = sole.Work.CanonicalTitle, sole.Confidence
	}
	return match
}

// withoutRefused unlinks the files a person took off the release group they were placed on.
func withoutRefused(match batch.UnitMatch, rules []learned.Rule) batch.UnitMatch {
	refused := func(external model.ExternalID) bool {
		return slices.ContainsFunc(rules, func(rule learned.Rule) bool {
			return rule.Refuses && rule.Targets(external.Provider, external.ExternalID, 0)
		})
	}
	for relPath, file := range match.Files {
		if file.Work != nil && refused(file.Work.External) {
			match.Files[relPath] = batch.FileMatch{Passes: file.Passes, Unplaced: true, Candidates: file.Candidates}
		}
	}
	if match.External != nil && refused(*match.External) {
		match.External, match.Title, match.Confidence = nil, "", 0
	}
	return match
}

// matchNames is MatchUnits by the units' names alone.
func (m Matcher) matchNames(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	if m.search == nil {
		return matches
	}
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	identifiers := []model.Identifier{NewSearchIdentifier(SearchIdentifierConfig{Tags: unreadTags{}, Search: m.search})}
	cfg := model.ChainConfig{AcceptThreshold: DefaultAcceptThreshold, AmbiguityThreshold: request.Threshold}
	batch.ResolveAll(ctx, request.Units, func(ctx context.Context, index int) {
		unit := request.Units[index]
		if len(unit.Media) == 0 {
			return
		}
		named := unit
		named.Media = unit.Media[:1]
		result, err := IdentifyUnit(ctx, named, identifiers, cfg)
		if err != nil || result.Best == nil || result.Best.ExternalID == nil || result.Best.Confidence < batch.NameMatchFloor {
			return
		}
		matches[index] = batch.UnitMatch{
			External: result.Best.ExternalID, Title: nameMatchTitle(*result.Best),
			Confidence: result.Best.Confidence, Candidates: []model.Identification{*result.Best},
		}
	})
	return matches
}

// identifiers are IDENTIFY's rungs for one batch: embedded ids, then a search, then the audio's fingerprint.
func (m Matcher) identifiers(sourcePath string, tags Resolved) []model.Identifier {
	identifiers := []model.Identifier{NewMBIDIdentifier(tags)}
	if m.search != nil {
		identifiers = append(identifiers, NewSearchIdentifier(SearchIdentifierConfig{Tags: tags, Search: m.search}))
	}
	// No Enabled() check: without a key the identifier answers nothing, so one place decides whether the rung is on (D12).
	if m.acoustID != nil {
		identifiers = append(identifiers, NewAcoustIDIdentifier(AcoustIDIdentifierConfig{
			Fingerprints: m.fingerprints, Lookup: m.acoustID,
			Absolute: func(relPath string) string { return path.Join(sourcePath, relPath) },
		}))
	}
	return identifiers
}

// refineUnit improves one unit's chain result; it must be safe to call concurrently.
type refineUnit func(ctx context.Context, unit inspect.Unit, result model.ChainResult) (model.ChainResult, *AlbumPlacement)

// recalled applies what corrections taught over refine's pick; a changed pick drops the tracklist placement fitted to it.
func (m Matcher) recalled(categoryID int64, sourcePath string, refine refineUnit) refineUnit {
	if m.Recall.Rules == nil {
		return refine
	}
	return func(ctx context.Context, unit inspect.Unit, result model.ChainResult) (model.ChainResult, *AlbumPlacement) {
		var placement *AlbumPlacement
		if refine != nil {
			result, placement = refine(ctx, unit, result)
		}
		result, changed := m.Recall.Chain(ctx, batch.MatchRequest{CategoryID: categoryID, SourcePath: sourcePath}, unit, result)
		if changed {
			placement = nil
		}
		return result, placement
	}
}

// albumRefiner matches units as albums over the batch's probes, then by their audio; nil without an album lookup.
// seeds are release groups always scored, whatever the files' names recall.
func (m Matcher) albumRefiner(sourcePath string, relPaths []string, probes []mediatool.Probe, threshold float64, seeds []string) refineUnit {
	if m.albums == nil {
		return nil
	}
	naming := AudioNaming{Fingerprints: m.fingerprints, AcoustID: m.acoustID, Albums: m.albums}
	byPath := make(map[string]mediatool.Probe, len(probes))
	for index, probe := range probes {
		byPath[relPaths[index]] = probe
	}
	return func(ctx context.Context, unit inspect.Unit, result model.ChainResult) (model.ChainResult, *AlbumPlacement) {
		unitSeeds := seeds
		if named := NamedReleaseOf(unit); named != "" {
			// The folder names the release: the files' own ids name its singles, so only the whole tracklist may decide.
			unitSeeds = append(slices.Clone(seeds), named)
			result.Best = nil
		}
		refined, placement, err := RefineUnitByAlbum(ctx, m.albums, unit, byPath, result, threshold, unitSeeds)
		if err != nil {
			m.logger.Warn("import album identification failed", slog.String("unit", unit.Directory), slog.Any("error", err))
		}
		// Still nothing: name the files from their audio (D12), as a scan does.
		if refined.Best == nil && placement == nil {
			audio, audioPlacement, err := RefineUnitByAudio(ctx, naming, unit, byPath,
				func(relPath string) string { return path.Join(sourcePath, relPath) }, refined, threshold, unitSeeds)
			if err != nil {
				m.logger.Warn("import audio identification failed", slog.String("unit", unit.Directory), slog.Any("error", err))
			} else {
				refined, placement = audio, audioPlacement
			}
		}
		// No tracklist fitted and the fingerprints name an album and its namesake equally: the folder's name may choose.
		if refined.Best == nil && placement == nil {
			folder := path.Base(path.Join(sourcePath, commonDirectory(unitPaths(unit))))
			broken, err := BreakTieByFolder(ctx, m.albums, refined, folder, len(unit.Media), threshold)
			if err != nil {
				m.logger.Warn("import folder name could not be checked", slog.String("unit", unit.Directory), slog.Any("error", err))
			}
			refined = broken
		}
		return refined, placement
	}
}
