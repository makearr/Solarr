package comic

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/importing/rules"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/natsort"
)

// GuessFloor is the least confidence a held folder's guessed series is placed at by "Commit anyway".
const GuessFloor = 0.9

// ImporterConfig is what an Importer needs; Logger, RenameOnImport, ExtraFiles, AfterPlacing and Exclusions are optional.
type ImporterConfig struct {
	works.ImportDeps
	Resolver Resolver
	// Recall leaves out the files a person took off a series.
	Recall batch.Recall
}

// Importer is the comic module's batch importer: it works out which series a download holds and which issues, volumes or
// chapters each file is, names and places the files below the series' folder, and records them against their parts.
type Importer struct {
	works.Importer
	placing
}

type placing struct {
	config ImporterConfig
}

// NewImporter builds the importer.
func NewImporter(config ImporterConfig) Importer {
	units := placing{config: config}
	return Importer{works.NewImporter(works.ImporterConfig{
		MediaType: MediaType, Noun: "series", Units: units, Matcher: Matcher{Resolver: config.Resolver, FS: config.FS}, Adder: config.Resolver,
		Acquisitions: config.Acquisitions, Desired: config.Desired, Identity: config.Identity, Logger: config.Logger, AfterPlacing: config.AfterPlacing,
		Recall: config.Recall, Names: works.NameSplit{Read: nameReading}, FS: config.FS,
	}), units}
}

var (
	_ batch.Importer      = Importer{}
	_ batch.HeldCommitter = Importer{}
)

// comicFiles are the unit's comic files, in the order their names sort as numbers.
func comicFiles(unit inspect.Unit) []inspect.File {
	var files []inspect.File
	for _, file := range unit.Media {
		if Includes(file.RelPath) {
			files = append(files, file)
		}
	}
	slices.SortStableFunc(files, func(a, b inspect.File) int { return natsort.Compare(a.RelPath, b.RelPath) })
	return files
}

// downloadClaims are what the download's own folder name says, the weakest evidence of a file.
func downloadClaims(folderName string) []parsecomic.Claim {
	if folderName == "" {
		return nil
	}
	return []parsecomic.Claim{parsecomic.Parse(folderName)}
}

// ResolveNamed implements works.UnitPlacer: an id of the type's providers a person named.
func (p placing) ResolveNamed(ctx context.Context, categoryID int64, named batch.Named) (int64, error) {
	if !p.config.Resolver.Service.namesSeries(named.Provider) {
		return 0, fmt.Errorf("%w: %s %q is not a comic provider id", media.ErrInvalidAdd, named.Provider, named.ExternalID)
	}
	if p.config.Exclusions != nil {
		if err := p.config.Exclusions.Allow(ctx, MediaType, named.Provider, named.ExternalID); err != nil {
			return 0, err
		}
	}
	return p.config.Resolver.ByIDs(ctx, categoryID, map[string]string{named.Provider: named.ExternalID}), nil
}

// ByIDs is the series the ids name: the held one, else the one the providers give, added unmonitored.
func (r Resolver) ByIDs(ctx context.Context, categoryID int64, ids map[string]string) int64 {
	if id, held := r.Service.WorkByIDs(ctx, ids); held {
		return id
	}
	id, external := r.seriesByIDs(ctx, ids, Hint{}, 1)
	if external == nil {
		return id
	}
	added, _, err := r.EnsureWork(ctx, categoryID, *external, "")
	if err != nil {
		return 0
	}
	return added
}

// importFile is one file of a unit with what placing it needs.
type importFile struct {
	file  inspect.File
	facts Facts
	keys  []library.PartKey
}

// Place implements works.UnitPlacer: each file of the unit goes to the parts its name or metadata gives; a part that
// already has a file takes another only as an upgrade.
func (p placing) Place(ctx context.Context, request batch.Request, unit inspect.Unit, workID int64, upgrade bool) (*library.Placement, error) {
	now := p.config.Clock.Now()
	files := comicFiles(unit)
	if len(files) == 0 {
		return nil, batch.ErrNothingToPlace
	}
	files = p.ofOneSeries(ctx, files, workID)
	manga := isMangaKind(p.kindOf(request.CategoryID))
	var chosen []importFile
	for _, file := range files {
		absolute := path.Join(request.SourcePath, file.RelPath)
		if rejection := rules.Unpacking(absolute, false); rejection != nil {
			return nil, &batch.RejectedError{MediaType: MediaType, Rejections: []model.Rejection{*rejection}}
		}
		facts, err := Probe(ctx, p.config.FS, absolute)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if rejection := rules.Readable(err); rejection != nil && pageArchives[strings.ToLower(path.Ext(file.RelPath))] {
			return nil, &batch.RejectedError{MediaType: MediaType, Rejections: []model.Rejection{*rejection}}
		}
		claims := append(claimsOfPath(file.RelPath, facts), downloadClaims(request.FolderName())...)
		keys := taughtKeys(ctx, p.config.Recall, request.CategoryID, workID, file.RelPath, manga, PartKeys(claims, manga))
		if len(keys) == 0 {
			keys = p.config.Resolver.Service.collectedParts(ctx, request.CategoryID, workID, claims)
		}
		if len(keys) == 0 && len(files) == 1 {
			keys = p.config.Resolver.Service.onlyPart(ctx, workID)
		}
		if len(keys) == 0 {
			continue
		}
		if manga {
			p.config.Resolver.Service.EnsureParts(ctx, request.CategoryID, workID, keys)
		}
		held, err := p.holdsAll(ctx, workID, keys)
		if err != nil {
			return nil, err
		}
		if held && !upgrade {
			continue
		}
		chosen = append(chosen, importFile{file: file, facts: facts, keys: keys})
	}
	if len(chosen) == 0 {
		return nil, batch.ErrNothingToPlace
	}
	placement, err := p.placeFiles(ctx, request, chosen, workID, upgrade, now)
	if placement != nil && len(files) < len(comicFiles(unit)) {
		// The files of another series stay held, not counted as placed.
		for _, each := range chosen {
			placement.SourceRels = append(placement.SourceRels, each.file.RelPath)
		}
	}
	return placement, err
}

// nameReading is the series a comic file's name says it is an issue, volume or chapter of.
func nameReading(name string) (works.NameReading, bool) {
	claim := claimOfFile(name)
	series := titlekey.Fold(claim.Series, titlekey.WordsNoArticle)
	if series == "" || claim.IssueNumber == "" && claim.Chapter == "" && claim.Volume == 0 {
		return works.NameReading{}, false
	}
	return works.NameReading{Title: series}, true
}

// ofOneSeries leaves out the files whose names say another series than the work's, so a hand commit of a mixed folder
// puts none of them on it: those named as the work is, else as the first that says a series.
func (p placing) ofOneSeries(ctx context.Context, files []inspect.File, workID int64) []inspect.File {
	var series []string
	readings := make([]string, len(files))
	for index, file := range files {
		reading, ok := nameReading(path.Base(file.RelPath))
		if !ok {
			continue
		}
		readings[index] = reading.Title
		if !slices.ContainsFunc(series, func(held string) bool { return works.SameNamed(held, reading.Title) }) {
			series = append(series, reading.Title)
		}
	}
	if len(series) < 2 {
		return files
	}
	wanted := series[0]
	if work, err := p.config.Identity.WorkIdentityOf(ctx, workID); err == nil {
		title := titlekey.Fold(work.CanonicalTitle, titlekey.WordsNoArticle)
		if index := slices.IndexFunc(series, func(held string) bool { return works.SameNamed(held, title) }); index >= 0 {
			wanted = series[index]
		}
	}
	var own []inspect.File
	for index, file := range files {
		if readings[index] == "" || works.SameNamed(readings[index], wanted) {
			own = append(own, file)
		}
	}
	return own
}

func (p placing) kindOf(categoryID int64) string { return p.config.Resolver.Service.kind(categoryID) }

// holdsAll says every part the keys name already has a file.
func (p placing) holdsAll(ctx context.Context, workID int64, keys []library.PartKey) (bool, error) {
	parts, missing, err := p.config.Series.ResolveParts(ctx, workID, keys)
	if err != nil {
		return false, err
	}
	if missing > 0 || len(parts) == 0 {
		return false, nil
	}
	covered, err := p.config.Resolver.Service.Reader.CoveredRefs(ctx, workID)
	if err != nil {
		return false, err
	}
	for _, part := range parts {
		if !covered[part.MediaRef] {
			return false, nil
		}
	}
	return true, nil
}

func (p placing) placeFiles(ctx context.Context, request batch.Request, chosen []importFile, workID int64, upgrade bool, now time.Time) (*library.Placement, error) {
	placerFiles := make([]placer.File, len(chosen))
	var total int64
	for index, each := range chosen {
		placerFiles[index] = placer.File{RelPath: each.file.RelPath, SizeBytes: each.file.SizeBytes}
		total += each.file.SizeBytes
	}
	hashes, err := p.config.Placer.CheckBlocked(ctx, request.SourcePath, placerFiles)
	if err != nil {
		return nil, err
	}
	detail, err := p.config.Reader.GetOf(ctx, MediaType, request.CategoryID, workID, now)
	if err != nil {
		return nil, fmt.Errorf("comic %d: %w", workID, err)
	}
	names, fileManagement := p.namingFor(request.CategoryID)
	destRoot, err := p.config.Placer.ChooseRoot(ctx, request.CategoryID, workID, affinityKey(detail.Summary.Title), total)
	if err != nil {
		return nil, err
	}
	methods := p.config.Placer.Methods(request.Ladder)
	var placed []placer.Placed
	var registered []library.RegisteredFile
	undo := func(cause error) (*library.Placement, error) {
		return nil, errors.Join(cause, p.config.Placer.Undo(placed), p.config.Physical.Unregister(context.WithoutCancel(ctx), registered))
	}
	physical := make([]library.PhysicalFile, 0, len(chosen))
	owners := make([]placer.Owner, 0, len(chosen))
	for index, each := range chosen {
		slot, named := namingOf(detail, each)
		destRel, _, err := names.RenderFile(slot, named, each.file.RelPath)
		if err != nil {
			return undo(fmt.Errorf("name %q: %w", each.file.RelPath, err))
		}
		if upgrade || slices.ContainsFunc(placed, func(done placer.Placed) bool { return done.Rel == destRel }) {
			destRel = p.config.Placer.FreeName(destRoot.Path, destRel)
		} else if destRel, err = p.config.Placer.Destination(ctx, destRoot.Path, destRel, path.Join(request.SourcePath, each.file.RelPath), each.file.SizeBytes); err != nil {
			return undo(err)
		}
		sourceAbs, destAbs := path.Join(request.SourcePath, each.file.RelPath), path.Join(destRoot.Path, destRel)
		method, err := mover.PlaceOneOnDisk(ctx, p.config.FS, sourceAbs, destAbs, each.file.SizeBytes, methods)
		if err != nil {
			return undo(fmt.Errorf("place %q: %w", each.file.RelPath, err))
		}
		placed = append(placed, placer.Placed{Source: sourceAbs, Dest: destAbs, Rel: destRel, Hash: hashes[index], Size: each.file.SizeBytes, Method: method})
		if method != mover.PlaceSymlink {
			p.config.Placer.Finish(destRoot, destAbs, fileManagement, time.Time{})
		}
		physical = append(physical, library.PhysicalFile{RelPath: destRel, SizeBytes: each.file.SizeBytes, QuickHash: hashes[index], FirstSeenAt: now})
		owners = append(owners, placer.Owner{SourceRel: each.file.RelPath, DestRel: destRel})
	}
	registered, err = p.config.Physical.RegisterBatch(ctx, destRoot.ID, physical)
	if err != nil {
		return undo(fmt.Errorf("register placed files: %w", err))
	}
	placement := &library.Placement{WorkID: workID}
	links := make([]library.SeriesFileLink, len(registered))
	for index, entry := range registered {
		placement.MediaObjectIDs = append(placement.MediaObjectIDs, entry.MediaObjectID)
		placement.LibraryPathIDs = append(placement.LibraryPathIDs, entry.LibraryPathID)
		placement.TransferMethods = append(placement.TransferMethods, string(placed[index].Method))
		links[index] = library.SeriesFileLink{MediaObjectID: entry.MediaObjectID, Parts: chosen[index].keys}
	}
	if _, err := p.config.Series.AttachFiles(ctx, now, workID, destRoot.ID, links); err != nil {
		return undo(err)
	}
	for index, entry := range registered {
		recordPageFacts(ctx, p.config.Physical, entry.MediaObjectID, path.Ext(chosen[index].file.RelPath), chosen[index].facts, now.Unix())
	}
	if p.config.ExtraFiles != nil {
		placement.Extras, _, placement.Left = p.config.Placer.Extras(ctx, placer.ExtraFiles{Extensions: p.config.ExtraFiles(request.CategoryID), WorkID: workID, CategoryID: request.CategoryID}, request.SourcePath, destRoot, nil, owners[:1], methods)
	}
	return placement, nil
}

func (p placing) namingFor(categoryID int64) (Naming, settings.FileManagement) {
	profile, fileManagement, mayRename := works.CategoryNaming(p.config.Categories, categoryID, p.config.RenameOnImport)
	names := NamingForKind(profile, p.kindOf(categoryID))
	names.RenameFiles = names.RenameFiles && mayRename
	return names, fileManagement
}

// affinityKey keeps a series' files in one folder on one root.
func affinityKey(title string) string {
	clean := strings.ToLower(strings.TrimSpace(title))
	if clean == "" {
		return ""
	}
	return MediaType + ":" + clean
}

// PlacementKey is the affinity key a series places under, for a root chosen before its first file.
func PlacementKey(title string) string { return affinityKey(title) }

// namingOf is the slot and the facts a file's name draws on: the series, and the first part the file holds.
func namingOf(detail library.SeriesDetailRow, each importFile) (string, FileNaming) {
	named := FileNaming{
		Series: detail.Summary.Title, Year: int(detail.Summary.Year), Publisher: detail.Summary.Fields["publisher"],
		Format: detail.Summary.Fields[FieldFormat], ComicVineID: detail.IDs[ProviderComicVine], MetronID: detail.IDs[ProviderMetron],
		OriginalFilename: strings.TrimSuffix(path.Base(each.file.RelPath), path.Ext(each.file.RelPath)),
	}
	named.Quality = strings.ToUpper(strings.TrimPrefix(path.Ext(each.file.RelPath), "."))
	if part := partOf(detail, each.keys[0].MediaRef); part != nil {
		// A part without a title of its own is stored under its number, which the name already has.
		if len(each.keys) == 1 && part.Title != partTitle(part.MediaRef) {
			named.IssueTitle = part.Title
		}
		named.ReleaseYear, _ = strconv.Atoi(part.Date[:min(4, len(part.Date))])
	}
	if info := embedded(each.facts); info != nil && named.ReleaseYear == 0 {
		named.ReleaseYear = info.Year
	}
	claims := claimsOfPath(each.file.RelPath, each.facts)
	for _, claim := range claims {
		if claim.Group != "" {
			named.ReleaseGroup = claim.Group
			break
		}
	}
	first, last := each.keys[0], each.keys[len(each.keys)-1]
	kind, number, _ := strings.Cut(first.MediaRef, ":")
	_, lastNumber, _ := strings.Cut(last.MediaRef, ":")
	printed := number
	if lastNumber != number {
		printed = number + "-" + lastNumber
	}
	switch kind {
	case PartVolume:
		named.Volume, _ = strconv.Atoi(number)
		if lastNumber != number {
			named.VolumeLast, _ = strconv.Atoi(lastNumber)
		}
		return SlotVolumeFile, named
	case PartChapter:
		named.Chapter = printed
		return SlotChapterFile, named
	case PartAnnual:
		named.Issue, named.Format = printed, "annual"
	case PartSpecial:
		named.Issue, named.Format = printed, "special"
	default:
		named.Issue = printed
	}
	return SlotIssueFile, named
}

// partOf is the series' part of a reference, nil when it has none.
func partOf(detail library.SeriesDetailRow, ref string) *library.SeriesEpisode {
	for index := range detail.Episodes {
		if detail.Episodes[index].MediaRef == ref {
			return &detail.Episodes[index]
		}
	}
	return nil
}

func partTitle(ref string) string {
	kind, number, _ := strings.Cut(ref, ":")
	return Part{Kind: kind, Number: number}.defaultTitle()
}

// recordPageFacts stores the page facts of a placed file where the quality step reads them.
func recordPageFacts(ctx context.Context, physical library.Physical, mediaObjectID int64, extension string, facts Facts, at int64) {
	pages := facts.Pages
	claim := library.AttributeClaim{Container: strings.TrimPrefix(strings.ToLower(extension), "."), ImageFormat: pages.Format, PageCount: pages.Count}
	scalars := library.MeasuredScalars{Width: pages.MedianShort, Height: pages.MedianLong, ProbeVersion: 1}
	_ = physical.RecordMeasured(ctx, mediaObjectID, claim, scalars, "", at)
}

var (
	_ batch.SizeFloor = Importer{}
	_ batch.BookFiles = Importer{}
	_ batch.Fitter    = Importer{}
)

// MediaSizeFloorBytes implements batch.SizeFloor: a comic archive weighs at least a few pages.
func (Importer) MediaSizeFloorBytes() int64 { return 1 << 10 }

// TakesBookFiles implements batch.BookFiles: the archives of a download are its media.
func (Importer) TakesBookFiles() bool { return true }

// Fit implements batch.Fitter: only comic archives are a comic's; a pdf may as well be a book.
func (Importer) Fit(unit inspect.Unit) float64 {
	fit := batch.FitCertain
	for _, file := range unit.Media {
		switch {
		case !Includes(file.RelPath):
			return 0
		case strings.EqualFold(path.Ext(file.RelPath), ".pdf"):
			fit = batch.FitPossible
		}
	}
	return fit
}
