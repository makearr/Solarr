// Package placer is the placing half of an import that every media type shares: which root a work goes to, how a file
// gets there, the blocked-content gate, permissions and taking a failed unit back.
package placer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/placement"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Roots is the settings-side facts placing a file needs.
type Roots interface {
	RootFolder(id int64) (settings.RootFolder, bool)
	CategoryRoots() []settings.CategoryRoot
	// RootStrategy is how the library picks a root for a new item.
	RootStrategy(categoryID int64) string
}

// Affinity keeps a work on one root once placed (section 11.7).
type Affinity interface {
	PlacementAffinity(ctx context.Context, categoryID int64, affinityKey string) (int64, bool, error)
	SetPlacementAffinity(ctx context.Context, categoryID int64, affinityKey string, rootFolderID, updatedAt int64) error
	PlacementCounts(ctx context.Context, categoryID int64) (map[int64]int64, error)
}

// Blocked is the ADR-53 hash gate: bytes that failed before never enter the library.
type Blocked interface {
	FindByHash(ctx context.Context, oshash, quickHash string, now int64) ([]library.BlockedContent, error)
}

// SubtitlePolicy answers what the quality settings of a work in a library keep of subtitles.
type SubtitlePolicy func(ctx context.Context, workID, categoryID int64) (subtitlefile.Policy, error)

// Config is what a Placer needs; Blocked, TransferLadder, GroupID and Logger are optional.
type Config struct {
	FS             fsx.FS
	Roots          Roots
	Affinity       Affinity
	Identity       library.Identity
	Blocked        Blocked
	Clock          clock.Clock
	Logger         *slog.Logger
	TransferLadder func() []mover.PlaceMethod
	GroupID        func(name string) (int, error)
	// SubtitlePolicy is what the quality profile of a work in a library keeps; nil keeps the defaults.
	SubtitlePolicy SubtitlePolicy
}

// Placer places the files of one unit for a media type that names them itself.
type Placer struct {
	config Config
	logger *slog.Logger
}

// New builds a Placer.
func New(config Config) Placer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Placer{config: config, logger: logger}
}

// Placed is one file put in a root, kept so a failed unit can be taken back.
type Placed struct {
	Source, Dest, Rel, Hash string
	Size                    int64
	Method                  mover.PlaceMethod
}

// copyOnly never moves the source or gives it a second name, so nothing done to the placed file reaches it.
var copyOnly = []string{string(mover.PlaceReflink), string(mover.PlaceCopy)}

// CopyOnly is the ladder of a file a person keeps.
func CopyOnly() []string { return slices.Clone(copyOnly) }

// CopiesOnly says a ladder is CopyOnly.
func CopiesOnly(ladder []string) bool { return slices.Equal(ladder, copyOnly) }

// Methods is the transfer ladder: the request's, else the configured one, else the default.
func (p Placer) Methods(ladder []string) []mover.PlaceMethod {
	methods := mover.DefaultLadder
	if p.config.TransferLadder != nil {
		if configured := p.config.TransferLadder(); len(configured) > 0 {
			methods = configured
		}
	}
	if len(ladder) > 0 {
		methods = make([]mover.PlaceMethod, len(ladder))
		for index, method := range ladder {
			methods[index] = mover.PlaceMethod(method)
		}
	}
	return methods
}

// FreeName is rel when nothing holds it, else the first numbered name beside it: a file that stays is never placed over.
func (p Placer) FreeName(rootPath, rel string) string {
	free := rel
	for n := 1; n <= maxFreeNames; n++ {
		if _, err := p.config.FS.Stat(path.Join(rootPath, free)); err != nil {
			break
		}
		free = mover.Numbered(rel, n)
	}
	return free
}

// Destination is the name an arriving file takes: rel, or a numbered one when other content holds rel. The same bytes
// at rel keep it, so the placing refuses them as there already.
func (p Placer) Destination(ctx context.Context, rootPath, rel, sourceAbs string, size int64) (string, error) {
	free, err := mover.FreeDestination(ctx, p.config.FS, sourceAbs, rootPath, rel, size)
	if err != nil {
		return "", fmt.Errorf("placer: destination %q: %w", rel, err)
	}
	return free, nil
}

// maxFreeNames bounds the names tried beside each other.
const maxFreeNames = 50

// File is one file to check against the blocked content.
type File struct {
	RelPath   string
	SizeBytes int64
}

// CheckBlocked hashes every file before any is placed and refuses the unit when one is blocked content (ADR-53).
func (p Placer) CheckBlocked(ctx context.Context, sourceRoot string, files []File) ([]string, error) {
	hashes := make([]string, len(files))
	for index, file := range files {
		hash, err := library.QuickHash(p.config.FS, path.Join(sourceRoot, file.RelPath), file.SizeBytes)
		if err != nil {
			return nil, err
		}
		hashes[index] = hash
		if p.config.Blocked == nil {
			continue
		}
		blocks, err := p.config.Blocked.FindByHash(ctx, "", hash, p.config.Clock.Now().Unix())
		if err != nil {
			return nil, err
		}
		if len(blocks) > 0 {
			return nil, fmt.Errorf("%w: %s matched %s", ErrBlockedContent, blocks[0].Reason, file.RelPath)
		}
	}
	return hashes, nil
}

// ErrBlockedContent is a unit whose bytes matched blocked_content (ADR-53); the message starts with model.ReasonBlockedContent.
var ErrBlockedContent = errors.New(model.ReasonBlockedContent)

// ErrNoRoot is a library that cannot take the work now: no root folder, none with room, or none online. The import
// keeps the download for a later try instead of failing the release (user, 2026-10-24).
var ErrNoRoot = errors.New("placer: no root folder can take it")

// ChooseRoot keeps a work where it already is: the root of a file it has, else its recorded affinity, else the
// placement strategy's choice. Files first, so a work moved to another root receives its next file there too.
func (p Placer) ChooseRoot(ctx context.Context, categoryID, workID int64, affinityKey string, bytes int64) (settings.RootFolder, error) {
	var existing *int64
	roots, err := p.config.Identity.WorkFileRoots(ctx, workID)
	if err != nil {
		return settings.RootFolder{}, fmt.Errorf("find existing work roots: %w", err)
	}
	if len(roots) > 0 {
		rootID := roots[0].RootFolderID
		existing = &rootID
	}
	root, decision, err := ResolveRoot(ctx, p.config.Roots, p.config.Affinity, categoryID, affinityKey, existing, bytes)
	if err != nil {
		return settings.RootFolder{}, err
	}
	if decision.Outcome != placement.OutcomePlaced {
		return settings.RootFolder{}, fmt.Errorf("%w: %s", ErrNoRoot, decision.Reason)
	}
	destRoot, ok := p.config.Roots.RootFolder(root.RootFolderID)
	if !ok {
		return settings.RootFolder{}, fmt.Errorf("%w: root folder %d has no known path", ErrNoRoot, root.RootFolderID)
	}
	if affinityKey == "" {
		return destRoot, nil
	}
	if err := p.config.Affinity.SetPlacementAffinity(ctx, categoryID, affinityKey, root.RootFolderID, p.config.Clock.Now().Unix()); err != nil {
		return settings.RootFolder{}, err
	}
	return destRoot, nil
}

// ResolveRoot asks placement for the root an item goes to: existing when it is on one already, else the one its key was
// placed on before, else the library's strategy.
func ResolveRoot(
	ctx context.Context, roots Roots, affinity Affinity, categoryID int64, affinityKey string, existing *int64, bytes int64,
) (placement.RootCandidate, placement.Decision, error) {
	if existing == nil && affinityKey != "" {
		if rootID, found, err := affinity.PlacementAffinity(ctx, categoryID, affinityKey); err != nil {
			return placement.RootCandidate{}, placement.Decision{}, err
		} else if found {
			existing = &rootID
		}
	}
	candidates, strategy := RootCandidates(roots, categoryID), placement.Strategy(roots.RootStrategy(categoryID))
	if strategy == placement.StrategyRoundRobin {
		counts, err := affinity.PlacementCounts(ctx, categoryID)
		if err != nil {
			return placement.RootCandidate{}, placement.Decision{}, err
		}
		for index := range candidates {
			candidates[index].PlacementCount = counts[candidates[index].RootFolderID]
		}
	}
	root, decision, err := placement.Resolve(placement.Request{
		CategoryID: categoryID, SizeBytes: bytes, Strategy: strategy,
		AffinityEnabled: affinityKey != "", AffinityKey: affinityKey, ExistingAffinityRoot: existing,
	}, candidates)
	if err != nil {
		return placement.RootCandidate{}, placement.Decision{}, fmt.Errorf("resolve placement: %w", err)
	}
	return root, decision, nil
}

// RootCandidates are a library's roots in placement form, in attachment order, each reserving what its settings keep free.
func RootCandidates(roots Roots, categoryID int64) []placement.RootCandidate {
	acceptsNew := map[int64]bool{}
	var order []int64
	seen := map[int64]settings.CategoryRoot{}
	for _, attachment := range roots.CategoryRoots() {
		if attachment.CategoryID != categoryID {
			continue
		}
		if _, known := seen[attachment.RootFolderID]; !known {
			seen[attachment.RootFolderID] = attachment
			order = append(order, attachment.RootFolderID)
		}
		if attachment.AcceptsNew {
			acceptsNew[attachment.RootFolderID] = true
		}
	}
	candidates := make([]placement.RootCandidate, 0, len(order))
	for _, id := range order {
		if root, ok := roots.RootFolder(id); ok {
			candidate := placement.CandidateOf(root, acceptsNew[id])
			candidate.Ord, candidate.Weight = seen[id].Order, seen[id].Weight
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

// Finish applies the library's Set Permissions and Change File Date to a placed file and answers what failed, which is
// logged and never the import's failure. dated is the date the file's modification time becomes, zero for none.
func (p Placer) Finish(root settings.RootFolder, fileAbs string, fileManagement settings.FileManagement, dated time.Time) []string {
	var warnings []string
	if fileManagement.ChangeFileDate == settings.FileDateReleaseDate && !root.ReadOnly && root.Writable && !dated.IsZero() {
		if err := p.config.FS.Chtimes(fileAbs, dated); err != nil {
			warnings = append(warnings, "file date not changed: "+err.Error())
		}
	}
	if fileManagement.SetPermissions {
		permissions, err := mover.PermissionsOf(fileManagement.FolderMode(), fileManagement.FileMode(), fileManagement.ChownGroup, p.config.GroupID)
		if err == nil {
			err = mover.ApplyPermissions(p.config.FS, root.Path, fileAbs, permissions)
		}
		if err != nil {
			warnings = append(warnings, "permissions not set: "+err.Error())
		}
	}
	for _, warning := range warnings {
		p.logger.Warn("import: "+warning, slog.String("path", fileAbs))
	}
	return warnings
}

// Undo takes back a failed unit's files: a moved file returns to its source, anything else is removed.
func (p Placer) Undo(placed []Placed) error {
	var failures []error
	for _, one := range placed {
		var err error
		if one.Method == mover.PlaceMove {
			// A take-back must finish, so it does not follow the caller's cancel.
			_, err = mover.PlaceOne(context.Background(), p.config.FS, one.Dest, one.Source, one.Size, []mover.PlaceMethod{mover.PlaceMove})
		} else {
			err = p.config.FS.Remove(one.Dest)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("import: could not take back %q: %w", one.Dest, err))
		}
	}
	return errors.Join(failures...)
}

// Owner is a placed file that other files of its unit may be named after.
type Owner struct{ SourceRel, DestRel string }

// ExtraFiles says which of a unit's other files are brought along: those with one of Extensions named after a placed
// file, and with Folder also the rest, into the folder of the placed files they sat beside (an album's cue sheet).
type ExtraFiles struct {
	Extensions []string
	Folder     bool
	// WorkID and CategoryID name whose quality profile says which subtitles are kept.
	WorkID, CategoryID int64
}

// extra is one of the unit's other files and where it would go.
type extra struct {
	file    inspect.File
	destRel string
	// owner is the placed video a subtitle belongs to, "" for any other file.
	owner string
	left  subtitlefile.Reason
}

// Extras brings along the unit's files named after a placed file under its new name, keeping what follows (".en.srt"),
// and with Folder the rest; one already there or not placeable is skipped, never the import's failure. Of a video's
// subtitles those its quality profile keeps are brought; left names the others, which stay in the source.
func (p Placer) Extras(
	ctx context.Context, wanted ExtraFiles, sourceRoot string, destRoot settings.RootFolder, others []inspect.File, owners []Owner, methods []mover.PlaceMethod,
) (extras []library.UnitExtra, skipped []string, left []library.LeftFile) {
	extensions := map[string]bool{}
	for _, extension := range wanted.Extensions {
		extensions["."+strings.ToLower(extension)] = true
	}
	var planned []extra
	for _, other := range others {
		if !extensions[strings.ToLower(path.Ext(other.RelPath))] || len(owners) == 0 {
			continue
		}
		one := extra{file: other}
		var owner *Owner
		one.destRel, owner = namedAfterOwner(owners, other.RelPath)
		if owner != nil && filekind.Of(other.RelPath) == filekind.Subtitle {
			one.owner = owner.DestRel
		}
		if one.destRel == "" && wanted.Folder {
			one.destRel = path.Join(besideOwners(owners, other.RelPath), fsx.SanitiseComponent(path.Base(other.RelPath)))
		}
		if one.destRel != "" {
			planned = append(planned, one)
		}
	}
	p.chooseSubtitles(ctx, wanted, sourceRoot, planned)
	claimed := map[string]bool{}
	for _, one := range planned {
		other, destRel := one.file, one.destRel
		if one.left != "" {
			left = append(left, library.LeftFile{RelPath: other.RelPath, Reason: string(one.left)})
			continue
		}
		destAbs := path.Join(destRoot.Path, destRel)
		if _, err := p.config.FS.Stat(destAbs); err == nil || claimed[destRel] {
			skipped = append(skipped, other.RelPath+": "+destRel+" already exists")
			continue
		}
		if _, err := mover.PlaceOneOnDisk(ctx, p.config.FS, path.Join(sourceRoot, other.RelPath), destAbs, other.SizeBytes, methods); err != nil {
			p.logger.Warn("import: could not bring an extra file along", slog.String("file", other.RelPath), slog.Any("error", err))
			skipped = append(skipped, other.RelPath+": "+err.Error())
			continue
		}
		claimed[destRel] = true
		extras = append(extras, library.UnitExtra{RootFolderID: destRoot.ID, RelPath: destRel})
	}
	return extras, skipped, left
}

// subtitleReadLimit is the most of a subtitle that is read to tell it from its neighbours.
const subtitleReadLimit = 8 << 20

// chooseSubtitles applies the quality profile to each placed video's subtitles: what is left out is marked, and what the
// content told apart takes that into its name.
func (p Placer) chooseSubtitles(ctx context.Context, wanted ExtraFiles, sourceRoot string, planned []extra) {
	groups := map[string][]int{}
	var order []string
	for index, one := range planned {
		if one.owner == "" {
			continue
		}
		if _, seen := groups[one.owner]; !seen {
			order = append(order, one.owner)
		}
		groups[one.owner] = append(groups[one.owner], index)
	}
	if len(order) == 0 {
		return
	}
	var policy subtitlefile.Policy
	if p.config.SubtitlePolicy != nil {
		found, err := p.config.SubtitlePolicy(ctx, wanted.WorkID, wanted.CategoryID)
		if err != nil {
			p.logger.Warn("import: could not read the quality profile for subtitles, using the defaults", slog.Any("error", err))
		} else {
			policy = found
		}
	}
	for _, owner := range order {
		members := groups[owner]
		stem := strings.TrimSuffix(owner, path.Ext(owner))
		files := make([]subtitlefile.File, len(members))
		for position, index := range members {
			files[position].Track, _ = subtitlefile.Of("x" + strings.TrimPrefix(planned[index].destRel, stem))
			// A lone subtitle has nothing to be told from, so it is not read.
			if len(members) > 1 {
				files[position].Data = p.readSubtitle(path.Join(sourceRoot, planned[index].file.RelPath))
			}
		}
		for position, choice := range subtitlefile.Choose(policy, files) {
			one := &planned[members[position]]
			one.left = choice.Left
			one.destRel = markedName(one.destRel, files[position].Track, choice)
		}
	}
}

// readSubtitle is a subtitle's content, nil when it cannot be read.
func (p Placer) readSubtitle(name string) []byte {
	file, err := p.config.FS.Open(name)
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, subtitleReadLimit))
	if err != nil {
		return nil
	}
	return data
}

// markedName adds to a subtitle's name what its content showed and its number among alike ones.
func markedName(destRel string, named subtitlefile.Track, choice subtitlefile.Choice) string {
	extension := path.Ext(destRel)
	name := strings.TrimSuffix(destRel, extension)
	if choice.Track.Forced && !named.Forced {
		name += ".forced"
	}
	if choice.Track.HearingImpaired && !named.HearingImpaired {
		name += ".hi"
	}
	if choice.Number > 0 {
		name += "." + strconv.Itoa(choice.Number)
	}
	return name + extension
}

// namedAfterOwner is where a file named after a placed file goes: the placed file's new name with what followed the old
// one, its extension lower-cased; "" for a file named after none.
func namedAfterOwner(owners []Owner, rel string) (string, *Owner) {
	owner, suffix := ownerOf(owners, rel)
	if owner == nil {
		owner, suffix = ownerOf(owners, outOfSubsFolder(rel))
	}
	if owner == nil {
		owner, suffix = languageSubtitle(owners, rel)
	}
	if owner == nil {
		return "", nil
	}
	extension := path.Ext(suffix)
	suffix = strings.TrimSuffix(suffix, extension) + strings.ToLower(extension)
	return strings.TrimSuffix(owner.DestRel, path.Ext(owner.DestRel)) + parsetv.CanonicalSubtitleSuffix(suffix), owner
}

// besideOwners is the new folder of the placed files that sat in rel's folder, else of the first placed file.
func besideOwners(owners []Owner, rel string) string {
	for _, owner := range owners {
		if path.Dir(owner.SourceRel) == path.Dir(rel) {
			return path.Dir(owner.DestRel)
		}
	}
	return path.Dir(owners[0].DestRel)
}

// ownerOf is the owner whose name most exactly prefixes rel ("S01E01E02.en.srt" is not the subtitle of "S01E01"), and what follows it.
func ownerOf(owners []Owner, rel string) (*Owner, string) {
	var owner *Owner
	var suffix string
	for index := range owners {
		stem := strings.TrimSuffix(owners[index].SourceRel, path.Ext(owners[index].SourceRel))
		named := len(rel) > len(stem) && strings.EqualFold(rel[:len(stem)], stem)
		rest := rel[min(len(stem), len(rel)):]
		if named && strings.HasPrefix(rest, ".") && (owner == nil || len(rest) < len(suffix)) {
			owner, suffix = &owners[index], rest
		}
	}
	return owner, suffix
}

// outOfSubsFolder moves a scene release's "Subs/Name.en.srt" up beside the video it is named after.
func outOfSubsFolder(rel string) string {
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	switch strings.ToLower(path.Base(dir)) {
	case "subs", "sub", "subtitles":
		return path.Join(path.Dir(dir), name)
	}
	return rel
}

// trackNumber is the stream number a release puts before a subtitle's language ("2_English.srt").
var trackNumber = regexp.MustCompile(`^\d{1,3}_`)

// languageSubtitle is the owner of a subtitle that names only a language: "Subs/English.srt" where the unit holds one
// video, "Subs/<video>/2_English.srt" the video its folder is named after.
func languageSubtitle(owners []Owner, rel string) (*Owner, string) {
	name := path.Base(rel)
	stem := strings.ReplaceAll(trackNumber.ReplaceAllString(strings.TrimSuffix(name, path.Ext(name)), ""), "_", ".")
	if stem == "" || !parsetv.IsSubtitleSuffix(stem) {
		return nil, ""
	}
	suffix := "." + stem + path.Ext(name)
	if len(owners) == 1 && outOfSubsFolder(rel) != rel {
		return &owners[0], suffix
	}
	if folder := path.Dir(rel); outOfSubsFolder(folder) != folder {
		owner, _ := ownerOf(owners, outOfSubsFolder(folder)+".")
		return owner, suffix
	}
	return nil, ""
}
