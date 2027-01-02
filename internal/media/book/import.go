package book

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/importing/rules"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// GuessFloor is the least confidence a held folder's guessed book is placed at by "Commit anyway".
const GuessFloor = 0.75

// ImporterConfig is what an Importer needs; Logger, RenameOnImport, ExtraFiles, AfterPlacing and Exclusions are
// optional.
type ImporterConfig struct {
	works.ImportDeps
	Resolver Resolver
	// Matcher is the format's IDENTIFY, the one its library scan asks in place.
	Matcher Matcher
	// Replace recycles a file a better reading replaced, keeperID the file that did; nil never replaces an audiobook.
	Replace func(ctx context.Context, mediaObjectID, categoryID, keeperID int64, replaced bool) error
}

// TagReader reads the tags of audio files, one result per path, as mediatool.Tool does.
type TagReader interface {
	ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error)
}

// Importer is the book module's batch importer: it works out which book a download holds, names and places its files
// below the author's folder, and records them as the book's. What it cannot place waits in the Review queue.
type Importer struct {
	works.Importer
	placing
}

// placing is the book's part of works.Importer.
type placing struct {
	config ImporterConfig
}

// resolvedEpisodes holds the tags a match read until Place takes them; it is bounded because a unit that resolves to
// nothing is never placed.
type resolvedEpisodes struct {
	mu    sync.Mutex
	units map[string][]EpisodeFile
}

const maxResolvedUnits = 64

func unitKey(request batch.Request, files []inspect.File) string {
	return fmt.Sprintf("%d\x00%s\x00%d\x00%s", request.CategoryID, request.SourcePath, len(files), files[0].RelPath)
}

func (r *resolvedEpisodes) keep(key string, files []EpisodeFile) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.units == nil || len(r.units) >= maxResolvedUnits {
		r.units = map[string][]EpisodeFile{}
	}
	r.units[key] = files
}

func (r *resolvedEpisodes) read(key string) ([]EpisodeFile, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	files, found := r.units[key]
	return files, found
}

func (r *resolvedEpisodes) forget(key string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.units, key)
}

// NewImporter builds the importer.
func NewImporter(config ImporterConfig) Importer {
	if config.Matcher.episodes == nil {
		config.Matcher.episodes = &resolvedEpisodes{}
	}
	units := placing{config: config}
	var names works.NameSplit
	if !config.Resolver.Service.Format.ByFolder {
		names.Read = nameReading
	}
	return Importer{works.NewImporter(works.ImporterConfig{
		MediaType: "book", Noun: "book", Matcher: config.Matcher, Adder: config.Matcher.Resolver, Units: units, Names: names, FS: config.FS,
		Acquisitions: config.Acquisitions, Desired: config.Desired, Identity: config.Identity, Logger: config.Logger, AfterPlacing: config.AfterPlacing,
	}), units}
}

func (p placing) format() Format { return p.config.Resolver.Service.Format }

// MediaSizeFloorBytes implements batch.SizeFloor.
func (i Importer) MediaSizeFloorBytes() int64 { return i.format().SizeFloorBytes }

// TakesBookFiles implements batch.BookFiles: an ebook download's files are its media.
func (i Importer) TakesBookFiles() bool { return !i.format().ByFolder }

var (
	_ batch.Importer      = Importer{}
	_ batch.HeldCommitter = Importer{}
	_ batch.SizeFloor     = Importer{}
	_ batch.BookFiles     = Importer{}
)

// ResolveNamed implements works.UnitPlacer: an id of the format's providers a person named.
func (p placing) ResolveNamed(ctx context.Context, categoryID int64, named batch.Named) (int64, error) {
	ids, ok := p.format().NamedIDs(named.Provider, named.ExternalID)
	if !ok {
		return 0, fmt.Errorf("%w: %s %q is not a book id", media.ErrInvalidAdd, named.Provider, named.ExternalID)
	}
	if p.config.Exclusions != nil {
		if err := p.config.Exclusions.Allow(ctx, p.format().MediaType, named.Provider, named.ExternalID); err != nil {
			return 0, err
		}
	}
	return p.config.Resolver.ByIDs(ctx, categoryID, ids, named.Seen)
}

func (p placing) bookFiles(unit inspect.Unit) []inspect.File { return bookFilesOf(p.format(), unit) }

// placeUnit places the book's files: an ebook's file (each format a version of it), or an audiobook's chapters as its
// numbered parts. A book that already has files takes more only as an upgrade of an ebook.
// Place implements works.UnitPlacer; it places several files of an audiobook folder, so it is not works.PlaceSingleFile.
func (p placing) Place(ctx context.Context, request batch.Request, unit inspect.Unit, workID int64, upgrade bool) (*library.Placement, error) {
	now := p.config.Clock.Now()
	format := p.format()
	files := p.bookFiles(unit)
	if len(files) == 0 {
		return nil, batch.ErrNothingToPlace
	}
	episodes := p.isEpisodeLibrary(request.CategoryID)
	roots, err := p.config.Identity.WorkFileRoots(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("book %d: find existing roots: %w", workID, err)
	}
	// A show keeps taking episodes; any other book that has files takes more only as an upgrade.
	if len(roots) > 0 && !episodes && !upgrade {
		return nil, batch.ErrNothingToPlace
	}
	// An audiobook is one set: it is replaced only by a reading of a wanted narrator, and then as a whole.
	var readBy string
	var replaced []int64
	if format.ByFolder && !episodes {
		preferred, _, err := p.config.Reader.Narrators(ctx, workID, RoleNarrator)
		if err != nil {
			return nil, fmt.Errorf("book %d: %w", workID, err)
		}
		facts, err := NamingFacts(ctx, p.config.Reader, format, request.CategoryID, workID, now)
		if err != nil {
			return nil, err
		}
		var asked bool
		readBy, asked = p.heardIn(ctx, request, files, preferred, facts)
		if len(roots) > 0 {
			if !asked || p.config.Replace == nil {
				return nil, batch.ErrNothingToPlace
			}
			if replaced, err = p.filesOf(ctx, request.CategoryID, workID); err != nil {
				return nil, err
			}
		}
	}
	for _, file := range files {
		if rejection := rules.Unpacking(path.Join(request.SourcePath, file.RelPath), false); rejection != nil {
			return nil, &batch.RejectedError{MediaType: "book", Rejections: []model.Rejection{*rejection}}
		}
	}
	placerFiles := make([]placer.File, len(files))
	var total int64
	for index, file := range files {
		placerFiles[index] = placer.File{RelPath: file.RelPath, SizeBytes: file.SizeBytes}
		total += file.SizeBytes
	}
	hashes, err := p.config.Placer.CheckBlocked(ctx, request.SourcePath, placerFiles)
	if err != nil {
		return nil, err
	}
	basics, err := p.config.Reader.Basics(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("book %d: %w", workID, err)
	}
	names, fileManagement := p.namingFor(request.CategoryID)
	destRoot, err := p.config.Placer.ChooseRoot(ctx, request.CategoryID, workID, affinityKey(format, basics.Title), total)
	if err != nil {
		return nil, err
	}
	facts, err := NamingFacts(ctx, p.config.Reader, format, request.CategoryID, workID, now)
	if err != nil {
		return nil, err
	}
	if readBy != "" {
		facts.Narrator = readBy
	}
	var episodeOf []EpisodePlacement
	if episodes {
		episodeOf = p.episodesFor(ctx, request, files)
	}
	methods := p.config.Placer.Methods(request.Ladder)
	var placed []placer.Placed
	var registered []library.RegisteredFile
	undo := func(cause error) (*library.Placement, error) {
		return nil, errors.Join(cause, p.config.Placer.Undo(placed), p.config.Physical.Unregister(context.WithoutCancel(ctx), registered))
	}
	physical := make([]library.PhysicalFile, 0, len(files))
	owners := make([]placer.Owner, 0, len(files))
	for index, file := range files {
		named := facts
		named.PartNumber, named.PartCount = index+1, len(files)
		if episodes {
			// The work is the show and the file one episode of it.
			named.Series, named.Title, named.PartNumber, named.PartCount = facts.Title, episodeOf[index].Title, 0, 1
		}
		if !format.ByFolder {
			// Each ebook file is the whole book in its own format, never a part.
			named.PartNumber, named.PartCount = 0, 1
		}
		named.OriginalFilename = strings.TrimSuffix(path.Base(file.RelPath), path.Ext(file.RelPath))
		named.ReleaseGroup = releaseGroupOf(file.RelPath)
		destRel, _, err := names.RenderBook(named, file.RelPath)
		if err != nil {
			return undo(fmt.Errorf("name %q: %w", file.RelPath, err))
		}
		if upgrade || slices.ContainsFunc(placed, func(done placer.Placed) bool { return done.Rel == destRel }) {
			destRel = p.config.Placer.FreeName(destRoot.Path, destRel)
		} else if destRel, err = p.config.Placer.Destination(ctx, destRoot.Path, destRel, path.Join(request.SourcePath, file.RelPath), file.SizeBytes); err != nil {
			return undo(err)
		}
		sourceAbs, destAbs := path.Join(request.SourcePath, file.RelPath), path.Join(destRoot.Path, destRel)
		method, err := mover.PlaceOneOnDisk(ctx, p.config.FS, sourceAbs, destAbs, file.SizeBytes, methods)
		if err != nil {
			return undo(fmt.Errorf("place %q: %w", file.RelPath, err))
		}
		placed = append(placed, placer.Placed{Source: sourceAbs, Dest: destAbs, Rel: destRel, Hash: hashes[index], Size: file.SizeBytes, Method: method})
		if method != mover.PlaceSymlink {
			p.config.Placer.Finish(destRoot, destAbs, fileManagement, works.ReleaseInstant(basics.ReleasedOn))
		}
		physical = append(physical, library.PhysicalFile{RelPath: destRel, SizeBytes: file.SizeBytes, QuickHash: hashes[index], FirstSeenAt: now})
		owners = append(owners, placer.Owner{SourceRel: file.RelPath, DestRel: destRel})
	}
	registered, err = p.config.Physical.RegisterBatch(ctx, destRoot.ID, physical)
	if err != nil {
		return undo(fmt.Errorf("register placed files: %w", err))
	}
	placement := &library.Placement{WorkID: workID}
	for index, entry := range registered {
		placement.MediaObjectIDs = append(placement.MediaObjectIDs, entry.MediaObjectID)
		placement.LibraryPathIDs = append(placement.LibraryPathIDs, entry.LibraryPathID)
		placement.TransferMethods = append(placement.TransferMethods, string(placed[index].Method))
	}
	if episodes {
		links := make([]library.SeriesFileLink, len(registered))
		for index, entry := range registered {
			links[index] = library.SeriesFileLink{MediaObjectID: entry.MediaObjectID, Parts: []library.PartKey{{MediaRef: episodeOf[index].Ref}}, KeepMonitoring: true}
		}
		result, err := p.config.Series.AttachFiles(ctx, now, workID, destRoot.ID, links)
		if err != nil || len(result.Unresolved) > 0 {
			return undo(errors.Join(err, fmt.Errorf("show %d: %d files matched no episode", workID, len(result.Unresolved))))
		}
	} else {
		attached, err := p.config.Series.AttachWholeFiles(ctx, now, workID, destRoot.ID, placement.MediaObjectIDs, works.NewItem(p.config.Categories, request.CategoryID))
		if err != nil {
			return undo(err)
		}
		placement.ItemID = attached.ItemID
	}
	if readBy != "" {
		hold := p.config.Series.SetHeldNarrators
		if len(replaced) > 0 {
			hold = p.config.Series.ReplaceHeldNarrators
		}
		if err := hold(ctx, now, workID, []string{readBy}); err != nil {
			return undo(err)
		}
	}
	for _, old := range replaced {
		// A file that cannot be recycled stays beside the new reading; the import stands.
		if err := p.config.Replace(ctx, old, request.CategoryID, placement.MediaObjectIDs[0], true); err != nil && p.config.Logger != nil {
			p.config.Logger.Warn("the replaced reading was not recycled", slog.Int64("work_id", workID), slog.Any("error", err))
		}
	}
	if p.config.ExtraFiles != nil {
		placement.Extras, _, placement.Left = p.config.Placer.Extras(ctx, placer.ExtraFiles{Extensions: p.config.ExtraFiles(request.CategoryID), WorkID: workID, CategoryID: request.CategoryID}, request.SourcePath, destRoot, unit.Other, owners[:1], methods)
	}
	return placement, nil
}

// filesOf are the media objects the book's item in a library has now.
func (p placing) filesOf(ctx context.Context, categoryID, workID int64) ([]int64, error) {
	items, err := p.config.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("book %d: %w", workID, err)
	}
	var out []int64
	for _, item := range items {
		if item.CategoryID != categoryID {
			continue
		}
		files, err := p.config.Reader.ItemFiles(ctx, item.ID)
		if err != nil {
			return nil, fmt.Errorf("book %d: %w", workID, err)
		}
		for _, file := range files {
			if !slices.Contains(out, file.File.MediaObjectID) {
				out = append(out, file.File.MediaObjectID)
			}
		}
	}
	return out, nil
}

func (p placing) namingFor(categoryID int64) (Naming, settings.FileManagement) {
	profile, fileManagement, mayRename := works.CategoryNaming(p.config.Categories, categoryID, p.config.RenameOnImport)
	kind := ""
	if category, found := p.config.Categories.Category(categoryID); found {
		kind = category.Kind
	}
	names := p.format().NamingForLibrary(profile, kind)
	names.RenameFiles = names.RenameFiles && mayRename
	return names, fileManagement
}

// PlacementKey is the affinity key a book of the format places under, for a root chosen before its first file.
func PlacementKey(format Format, title string) string { return affinityKey(format, title) }

// affinityKey keeps a book's files in one folder on one root.
func affinityKey(format Format, title string) string {
	clean := strings.ToLower(strings.TrimSpace(title))
	if clean == "" {
		return ""
	}
	return format.MediaType + ":" + clean
}

// unknownAuthor names the author folder of a book with no author credit.
const unknownAuthor = "Unknown Author"

// NamingFacts gathers what a book's file names draw on: its title, year, first author and narrator, series and ids.
func NamingFacts(ctx context.Context, reader library.SeriesReader, format Format, categoryID, workID int64, now time.Time) (FileNaming, error) {
	detail, err := reader.GetOf(ctx, format.MediaType, categoryID, workID, now)
	if err != nil {
		return FileNaming{}, fmt.Errorf("book %d: %w", workID, err)
	}
	facts := FileNaming{
		Title: detail.Summary.Title, Year: int(detail.Summary.Year), Subtitle: detail.Summary.Fields[FieldSubtitle],
		Series: detail.Summary.Fields[FieldSeries], SeriesPosition: detail.Summary.Fields[FieldSeriesPosition],
		ISBN: detail.IDs[format.Provider(ProviderISBN)], ASIN: detail.IDs[ProviderAudible],
	}
	credits := slices.Clone(detail.Credits)
	slices.SortStableFunc(credits, func(a, b library.SeriesCreditRow) int { return cmp.Compare(a.Order, b.Order) })
	for _, credit := range credits {
		switch {
		case credit.Role == RoleAuthor && facts.Author == "":
			facts.Author = credit.Name
		case credit.Role == RoleNarrator && facts.Narrator == "":
			facts.Narrator = credit.Name
		}
	}
	if facts.Author == "" {
		facts.Author = unknownAuthor
	}
	return facts, nil
}

// releaseGroupOf is the release group a file's name credits.
func releaseGroupOf(relPath string) string {
	info, _ := parsebook.Parse(path.Base(relPath))
	return info.ReleaseGroup
}

func (p placing) isEpisodeLibrary(categoryID int64) bool {
	category, found := p.config.Categories.Category(categoryID)
	return found && isEpisodeLibrary(category)
}

// episodesOf places the unit's files as episodes through the scan's own resolver: the same show work and part refs, none
// for a show the files are less surely than floor (0 takes any). lookOnly adds nothing to the library.
func (m Matcher) episodesOf(ctx context.Context, request batch.Request, files []inspect.File, floor float64, lookOnly bool) []EpisodePlacement {
	key := unitKey(request, files)
	// Looking keeps what it read for the add and the placing that follow.
	episodeFiles, read := m.episodes.read(key)
	if !read {
		episodeFiles = m.observe(ctx, request, files)
		if lookOnly {
			m.episodes.keep(key, episodeFiles)
		}
	}
	resolver := m.Resolver
	resolver.LookOnly = lookOnly
	return resolver.PlaceEpisodes(ctx, request.CategoryID, episodeFiles, floor, nil)
}

// observe is what the unit's files say of themselves.
func (m Matcher) observe(ctx context.Context, request batch.Request, files []inspect.File) []EpisodeFile {
	episodeFiles := make([]EpisodeFile, len(files))
	var tags []mediatool.Probe
	if m.Tags != nil {
		paths := make([]string, len(files))
		for i, file := range files {
			paths[i] = path.Join(request.SourcePath, file.RelPath)
		}
		if read, err := m.Tags.ReadTags(ctx, paths); err == nil && len(read) == len(files) {
			tags = read
		}
	}
	for i, file := range files {
		// The download's own folder names the show of a file that sits loose in it.
		one := EpisodeFile{RelPath: path.Join(request.FolderName(), file.RelPath), Readable: true}
		if tags != nil && tags[i].Err == nil {
			one.Tags, one.Seconds = tags[i].Tags, tags[i].Measured.Duration.Seconds()
		}
		episodeFiles[i] = one
	}
	return episodeFiles
}

// episodesFor is where Place puts each file of the unit: the show is resolved by then, so no floor applies.
func (p placing) episodesFor(ctx context.Context, request batch.Request, files []inspect.File) []EpisodePlacement {
	defer p.config.Matcher.episodes.forget(unitKey(request, files))
	return p.config.Matcher.episodesOf(ctx, request, files, 0, false)
}

// showOf is the show the unit's episodes belong to: the library's work, or by its name one still to add, which EnsureUnit
// does. A show less sure than the request's floor (a second opinion asks more) is only the one candidate.
func (m Matcher) showOf(ctx context.Context, request batch.Request, files []inspect.File) batch.UnitMatch {
	placements := m.episodesOf(ctx, request, files, request.Floor(m.Resolver.Threshold)(), true)
	if workID := showOfPlacements(placements); workID != 0 {
		return batch.UnitMatchOf(workID, nil)
	}
	for _, one := range placements {
		if one.Held == nil {
			continue
		}
		external := model.ExternalID{
			Provider: m.format().Provider(ProviderPodcast), ExternalID: PersonKey(one.Held.Name), Confidence: one.Held.Confidence, Title: one.Held.Name,
		}
		if one.Held.Addable {
			external.Confidence = 1
			return batch.UnitMatch{External: &external, Title: one.Held.Name, Confidence: 1}
		}
		return batch.UnitMatchOf(0, []model.Identification{{
			Strategy: "parse", Precedence: model.PrecedenceSearched, Confidence: one.Held.Confidence, ExternalID: &external,
		}})
	}
	return batch.UnitMatch{}
}

// ResolveNamedHeld implements works.HeldNamer: a held show a person committed is added from the unit's own files, which
// carry the show's name; its id alone does not.
func (p placing) ResolveNamedHeld(ctx context.Context, request batch.HeldRequest, named batch.Named) (int64, bool, error) {
	if strings.TrimSuffix(named.Provider, ":"+p.format().MediaType) != ProviderPodcast || !p.isEpisodeLibrary(request.CategoryID) {
		return 0, false, nil
	}
	files := p.bookFiles(request.Unit)
	if len(files) == 0 {
		return 0, true, batch.ErrNothingToPlace
	}
	asked := batch.Request{SessionID: request.SessionID, CategoryID: request.CategoryID, SourcePath: request.SourcePath}
	workID := showOfPlacements(p.config.Matcher.episodesOf(ctx, asked, files, 0, false))
	if workID <= 0 {
		return 0, true, batch.ErrUnresolved
	}
	return workID, true, nil
}

func showOfPlacements(placements []EpisodePlacement) int64 {
	for _, one := range placements {
		if one.WorkID != 0 {
			return one.WorkID
		}
	}
	return 0
}

// nameReading is the book an ebook's name says: only a name with an author and a title stands for one, so a copy in
// another format named by its title alone splits nothing off.
func nameReading(name string) (works.NameReading, bool) {
	info, ok := parsebook.Parse(name)
	if !ok || info.Title == "" || info.Author == "" {
		return works.NameReading{}, false
	}
	return works.NameReading{Title: info.Title}, true
}
