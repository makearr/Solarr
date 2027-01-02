package review

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// Unidentified satisfies apiserver.UnidentifiedReader over library.Unidentified.
type Unidentified struct{ Unidentified library.Unidentified }

func (a Unidentified) ListUnidentified(
	ctx context.Context, rootFolderIDs []int64, cursor paginate.Cursor, pageSize int,
) ([]apiserver.UnidentifiedRow, error) {
	rows, err := a.Unidentified.List(ctx, rootFolderIDs, cursor, pageSize)
	if err != nil {
		return nil, err
	}

	views := make([]apiserver.UnidentifiedRow, len(rows))
	for index, row := range rows {
		views[index] = apiserver.UnidentifiedRow{
			MediaObjectID: row.MediaObjectID, RootFolderID: row.RootFolderID, RelPath: row.RelPath,
			Candidates:  toCandidateRows(row.Candidates),
			FirstSeenAt: time.Unix(row.FirstSeenAt, 0), LastSeenAt: time.Unix(row.LastSeenAt, 0),
			NextTryAt: nextTry(row.NextTryAt),
		}
	}
	return views, nil
}

// UnidentifiedResolver satisfies apiserver.UnidentifiedResolver: a file is placed through its library's media type.
type UnidentifiedResolver struct {
	Unidentified library.Unidentified
	Identity     library.Identity
	Attempts     library.Attempts
	Cache        *settings.Cache
	PlacingFiles func(mediaType string) (media.PlacingFiles, bool)
	Clock        clock.Clock
	Rematching   func(mediaType string) (media.Rematching, bool)
	Desired      library.Desired
	// Monitor wants a whole work; a rematch calls it when the work the files came from was wanted.
	Monitor func(ctx context.Context, workID int64) error
	// Moves, FS and Objects carry a file into a library its folder does not serve.
	Moves   renamejob.Engine
	FS      fsx.FS
	Objects library.Physical
	// Learned keeps what these corrections say of a name; Teach stores it and never fails the action.
	Learned library.Learned
	Teach   func(ctx context.Context, teaching library.Teaching)
}

func (a UnidentifiedResolver) teach(ctx context.Context, teaching library.Teaching) {
	if a.Teach != nil {
		a.Teach(ctx, teaching)
	}
}

func (a UnidentifiedResolver) GetUnidentified(
	ctx context.Context, mediaObjectID int64,
) (apiserver.UnidentifiedRow, error) {
	row, err := a.Unidentified.Get(ctx, mediaObjectID)
	if err != nil {
		return apiserver.UnidentifiedRow{}, err
	}
	return apiserver.UnidentifiedRow{
		MediaObjectID: row.MediaObjectID, RootFolderID: row.RootFolderID, RelPath: row.RelPath,
		Candidates:  toCandidateRows(row.Candidates),
		FirstSeenAt: time.Unix(row.FirstSeenAt, 0), LastSeenAt: time.Unix(row.LastSeenAt, 0),
		NextTryAt: nextTry(row.NextTryAt),
	}, nil
}

// ResolveUnidentified places the file in the library named, or the first of its root folder's libraries.
func (a UnidentifiedResolver) ResolveUnidentified(
	ctx context.Context, mediaObjectID int64, categoryID *int64, placement apiserver.FilePlacement, wholeFolder bool,
) (workID, resolved int64, err error) {
	entry, err := a.Unidentified.Get(ctx, mediaObjectID)
	if err != nil {
		return 0, 0, err
	}
	snapshot := a.Cache.Snapshot()
	libraries := snapshot.CategoriesForRootFolder(entry.RootFolderID)
	if categoryID == nil && len(libraries) > 0 {
		categoryID = &libraries[0]
	}
	if categoryID == nil || !slices.Contains(libraries, *categoryID) {
		return 0, 0, fmt.Errorf("%w: the file is in no such library", apiserver.ErrInvalidChoice)
	}
	category, _ := snapshot.Category(*categoryID)
	placing, ok := a.PlacingFiles(category.MediaType)
	if !ok {
		return 0, 0, apiserver.ErrNotBuiltForMediaType
	}
	workID, resolved, err = placing.PlaceFile(ctx, *categoryID, mediaObjectID, media.Placement{
		Provider: placement.Provider, ExternalID: placement.ExternalID, Group: placement.Group, Parts: placement.Parts,
		Seen: seenOf(entry.Candidates, placement.Provider, placement.ExternalID),
	}, wholeFolder)
	if errors.Is(err, media.ErrNotWired) {
		return workID, resolved, apiserver.ErrNotBuiltForMediaType
	}
	if errors.Is(err, media.ErrInvalidAdd) {
		return workID, resolved, fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	}
	if errors.Is(err, media.ErrSourceUnavailable) {
		return workID, resolved, fmt.Errorf("%w: %w", apiserver.ErrSeriesSourceUnavailable, err)
	}
	if err == nil && workID != 0 {
		shared := a.sharedFolder(ctx, workID, entry.RootFolderID)
		names := learned.CorrectedNames([]string{entry.RelPath}, shared)
		if wholeFolder && !shared(path.Dir(entry.RelPath)) {
			names = []string{path.Base(path.Dir(entry.RelPath))}
		}
		var over string
		if len(entry.Candidates) > 0 {
			over = entry.Candidates[0].Provider
		}
		a.teach(ctx, library.Teaching{
			CategoryID: *categoryID, Names: names, Provider: placement.Provider, ExternalID: placement.ExternalID,
			WorkID: workID, Over: over, Origin: learned.OriginReview,
		})
	}
	return workID, resolved, err
}

// sharedFolder answers whether a folder of these roots holds files of another work, so its name speaks for neither.
func (a UnidentifiedResolver) sharedFolder(ctx context.Context, workID int64, roots ...int64) func(folder string) bool {
	return func(folder string) bool {
		if folder == "." {
			return true
		}
		for _, root := range roots {
			byWork, err := a.Learned.FolderPaths(ctx, root, folder)
			if err != nil {
				return true
			}
			for other := range byWork {
				if other != workID {
					return true
				}
			}
		}
		return false
	}
}

// RematchWork moves a work's files onto the work named, for a library that serves every one of their folders.
func (a UnidentifiedResolver) RematchWork(ctx context.Context, workID, categoryID int64, provider, externalID string) (int64, error) {
	snapshot := a.Cache.Snapshot()
	category, found := snapshot.Category(categoryID)
	if !found {
		return 0, fmt.Errorf("%w: category %d", settings.ErrNotFound, categoryID)
	}
	rematcher, ok := a.Rematching(category.MediaType)
	if !ok {
		return 0, apiserver.ErrNotBuiltForMediaType
	}
	work, err := a.Identity.WorkIdentityOf(ctx, workID)
	if err != nil {
		return 0, err
	}
	files, err := a.Identity.WorkFileRoots(ctx, workID)
	if err != nil {
		return 0, err
	}
	for _, file := range files {
		if work.MediaType != category.MediaType || !slices.Contains(snapshot.CategoriesForRootFolder(file.RootFolderID), categoryID) {
			return 0, fmt.Errorf("%w: %s does not hold these files", apiserver.ErrInvalidChoice, category.Name)
		}
	}
	// Read first: a work left without files goes away with its wanted state.
	items, err := a.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return 0, err
	}
	wanted := false
	for _, item := range items {
		wanted = wanted || item.Monitored == 1
	}
	// Read before the files move to the other work.
	var renamed []string
	if a.Teach != nil {
		paths, err := a.Learned.WorkPaths(ctx, workID)
		if err != nil {
			return 0, err
		}
		var roots []int64
		for _, file := range files {
			if !slices.Contains(roots, file.RootFolderID) {
				roots = append(roots, file.RootFolderID)
			}
		}
		renamed = learned.CorrectedNames(paths, a.sharedFolder(ctx, workID, roots...))
	}
	target, err := rematcher.Rematch(ctx, categoryID, workID, media.Placement{Provider: provider, ExternalID: externalID})
	switch {
	case errors.Is(err, media.ErrNotWired):
		return 0, apiserver.ErrNotBuiltForMediaType
	case errors.Is(err, library.ErrSameWork):
		return 0, fmt.Errorf("%w: these files are that album already", apiserver.ErrInvalidChoice)
	case errors.Is(err, media.ErrRefused):
		return 0, fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	case err != nil:
		return target, err
	}
	a.teach(ctx, library.Teaching{
		CategoryID: categoryID, Names: renamed, Provider: provider, ExternalID: externalID,
		WorkID: target, Origin: learned.OriginRematch,
	})
	if wanted {
		if err := a.Monitor(ctx, target); err != nil {
			return 0, fmt.Errorf("the files moved, but the album they moved to is not monitored: %w", err)
		}
	}
	return target, nil
}

// PlaceElsewhere takes one file off the title it is on and places it on the one an id names, as a person's choice in
// Review would, so it is learned from like one. A file no library can place stays in the queue.
func (a UnidentifiedResolver) PlaceElsewhere(ctx context.Context, rootFolderID, mediaObjectID int64, ids []findings.ID) error {
	paths, err := a.Objects.PathsForObject(ctx, mediaObjectID)
	if err != nil {
		return err
	}
	relPath := ""
	for _, one := range paths {
		if one.RootFolderID == rootFolderID {
			relPath = one.RelPath
		}
	}
	if relPath == "" {
		return fmt.Errorf("file %d is no longer on that root folder", mediaObjectID)
	}
	if err := a.Identity.TakeBackFile(ctx, rootFolderID, mediaObjectID, relPath, a.Clock.Now().Unix()); err != nil {
		return err
	}
	refused := fmt.Errorf("no library of that folder places file %d by these ids", mediaObjectID)
	for _, categoryID := range a.Cache.Snapshot().CategoriesForRootFolder(rootFolderID) {
		for _, id := range ids {
			_, placed, err := a.ResolveUnidentified(ctx, mediaObjectID, &categoryID, apiserver.FilePlacement{Provider: id.Provider, ExternalID: id.ExternalID}, false)
			if err == nil && placed > 0 {
				return nil
			}
			if err != nil {
				refused = err
			}
		}
	}
	return refused
}

// MoveUnidentified moves a queued file under the same path into a root folder of a library its own folder does not serve.
func (a UnidentifiedResolver) MoveUnidentified(
	ctx context.Context, mediaObjectID, categoryID, rootFolderID int64, preview bool,
) (apiserver.UnidentifiedMove, error) {
	var move apiserver.UnidentifiedMove
	entry, err := a.Unidentified.Get(ctx, mediaObjectID)
	if err != nil {
		return move, err
	}
	snapshot := a.Cache.Snapshot()
	category, found := snapshot.Category(categoryID)
	if !found {
		return move, fmt.Errorf("%w: category %d", settings.ErrNotFound, categoryID)
	}
	if slices.Contains(snapshot.CategoriesForRootFolder(entry.RootFolderID), categoryID) {
		return move, fmt.Errorf("%w: %s serves this folder already", apiserver.ErrInvalidChoice, category.Name)
	}
	source, found := snapshot.RootFolder(entry.RootFolderID)
	if !found {
		return move, fmt.Errorf("%w: root folder %d", settings.ErrNotFound, entry.RootFolderID)
	}
	accepting := map[int64]bool{}
	for _, attachment := range snapshot.CategoryRoots() {
		if attachment.CategoryID == categoryID && attachment.AcceptsNew {
			accepting[attachment.RootFolderID] = true
		}
	}
	var destination settings.RootFolder
	for _, root := range snapshot.RootFoldersForCategory(categoryID) {
		if !accepting[root.ID] || root.ReadOnly || root.ID == source.ID {
			continue
		}
		move.Roots = append(move.Roots, apiserver.UnidentifiedMoveRoot{ID: root.ID, Path: root.Path})
		if root.ID == rootFolderID || (rootFolderID == 0 && destination.ID == 0) {
			destination = root
		}
	}
	move.From = path.Join(source.Path, entry.RelPath)
	if destination.ID == 0 {
		move.Refusal = fmt.Sprintf("%s has no such root folder that takes new files", category.Name)
		return move, nil
	}
	move.RootFolderID, move.To = destination.ID, path.Join(destination.Path, entry.RelPath)
	size, _, err := a.Objects.ObjectBytes(ctx, mediaObjectID)
	if err != nil {
		return move, err
	}
	move.SizeBytes = size
	if _, err := a.FS.Lstat(move.To); !errors.Is(err, fs.ErrNotExist) {
		move.Refusal = "a file is already there"
		return move, nil
	}
	file := mover.FileToMove{
		MediaObjectID: mediaObjectID, SourceRootFolderID: source.ID, SourceRelPath: entry.RelPath, SizeBytes: size,
		AffinityKey: fmt.Sprintf("object:%d", mediaObjectID), DestRootFolderID: destination.ID, DestRelPath: entry.RelPath,
		Companions: a.Moves.Companions(source.ID, mediaObjectID, entry.RelPath),
	}
	move.Companions = len(file.Companions)
	plan, _, err := a.Moves.StartFiles(ctx, []mover.FileToMove{file}, categoryID, "", true)
	if err != nil {
		return move, err
	}
	if len(plan.Refused) > 0 {
		move.Refusal = plan.Refused[0].Reason
		return move, nil
	}
	if len(plan.Moves) == 0 {
		return move, fmt.Errorf("plan the move of media object %d: nothing to do", mediaObjectID)
	}
	move.Instant = plan.Moves[0].SameFilesystem
	if preview {
		return move, nil
	}
	// Held before it moves, so no scan of the new folder matches it on the way.
	if err := a.Unidentified.Hold(ctx, mediaObjectID, a.Clock.Now().Unix()); err != nil {
		return move, err
	}
	if _, _, err := a.Moves.StartFiles(ctx, []mover.FileToMove{file}, categoryID, "", false); err != nil {
		return move, err
	}
	move.Started = true
	return move, nil
}

// TakeBackMatch detaches a folder's files from their works and holds them in the queue.
func (a UnidentifiedResolver) TakeBackMatch(ctx context.Context, rootFolderID int64, directory string, recursive bool) (int, []string, error) {
	// Taught before the works lose their files, and some are removed with them.
	if a.Teach != nil && directory != "" && directory != "." {
		byWork, err := a.Learned.FolderPaths(ctx, rootFolderID, directory)
		if err != nil {
			return 0, nil, err
		}
		for _, categoryID := range a.Cache.Snapshot().CategoriesForRootFolder(rootFolderID) {
			for workID, paths := range byWork {
				if !recursive {
					paths = slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return path.Dir(p) != directory })
				}
				alone := make([]string, len(paths))
				for index, file := range paths {
					alone[index] = path.Base(file)
				}
				a.teach(ctx, library.Teaching{
					CategoryID: categoryID, Names: learned.CorrectedNames(paths, a.sharedFolder(ctx, workID, rootFolderID)), Alone: alone, WorkID: workID, Refuses: true,
					Origin: learned.OriginUnmatch,
				})
			}
		}
	}
	result, err := a.Identity.TakeBackMatch(ctx, rootFolderID, directory, recursive, a.Clock.Now().Unix())
	return result.Files, result.WorksRemoved, err
}

func (a UnidentifiedResolver) MarkNotMedia(ctx context.Context, mediaObjectID int64) error {
	return a.Unidentified.MarkNotMedia(ctx, mediaObjectID, a.Clock.Now().Unix())
}

func (a UnidentifiedResolver) IdentificationAttempts(
	ctx context.Context, mediaObjectID int64,
) ([]apiserver.IdentificationAttempt, error) {
	attempts, err := a.Attempts.List(ctx, mediaObjectID)
	if err != nil {
		return nil, err
	}
	views := make([]apiserver.IdentificationAttempt, len(attempts))
	for i, attempt := range attempts {
		passes := make([]apiserver.IdentificationPass, len(attempt.Passes))
		for j, pass := range attempt.Passes {
			candidates := make([]apiserver.IdentificationCandidate, len(pass.Candidates))
			for k, candidate := range pass.Candidates {
				evidence := make([]apiserver.IdentificationEvidence, len(candidate.Evidence))
				for n, fact := range candidate.Evidence {
					evidence[n] = apiserver.IdentificationEvidence{Kind: fact.Kind, Detail: fact.Detail}
				}
				candidates[k] = apiserver.IdentificationCandidate{
					Strategy: candidate.Strategy, Provider: candidate.Provider, ExternalID: candidate.ExternalID,
					Confidence: candidate.Confidence, Evidence: evidence,
				}
			}
			passes[j] = apiserver.IdentificationPass{Pass: pass.Pass, Outcome: pass.Outcome, Candidates: candidates}
		}
		views[i] = apiserver.IdentificationAttempt{At: time.Unix(attempt.At, 0), Outcome: attempt.Outcome, Passes: passes}
	}
	return views, nil
}

// seenOf is what the stored suggestion of an id said of itself, empty when none names it.
func seenOf(candidates []library.Candidate, provider, externalID string) model.Seen {
	for _, candidate := range candidates {
		if candidate.Provider == provider && candidate.ExternalID == externalID {
			return model.Seen{Title: candidate.Title, Date: candidate.Date}
		}
	}
	return model.Seen{}
}

func toCandidateRows(from []library.Candidate) []apiserver.UnidentifiedCandidate {
	views := make([]apiserver.UnidentifiedCandidate, len(from))
	for index, candidate := range from {
		views[index] = apiserver.UnidentifiedCandidate{
			Strategy: candidate.Strategy, Provider: candidate.Provider,
			ExternalID: candidate.ExternalID, Confidence: candidate.Confidence, Title: candidate.Title, Date: candidate.Date, Studio: candidate.Studio, Picture: candidate.Picture,
			LengthDiffers: candidate.LengthDiffers(),
		}
	}
	return views
}

// nextTry is the zero time for a file that is due now (stored as 0).
func nextTry(unix int64) time.Time {
	if unix == 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0)
}
