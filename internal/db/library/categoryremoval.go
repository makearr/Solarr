package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// removalWorkChunk bounds the works one write ends; each work cascades into many rows.
const removalWorkChunk = 50

// CategoryRemovals ends what library.db holds for a deleted library; files on disk are never touched, so a rescan of a root restores its records.
type CategoryRemovals struct{ store *store.Store }

// NewCategoryRemovals builds it over an open library store.
func NewCategoryRemovals(opened *store.Store) CategoryRemovals {
	return CategoryRemovals{store: opened}
}

// Removed counts what a removal ended.
type Removed struct{ Works, Files int64 }

// Remove ends the library's wanted items, the works only it held, the file records on rootIDs (the roots no other library uses)
// and every row naming it; a failed run is finished by calling it again.
func (r CategoryRemovals) Remove(ctx context.Context, categoryID int64, rootIDs []int64) (Removed, error) {
	var removed Removed
	roots, err := jsonList(rootIDs)
	if err != nil {
		return removed, err
	}
	ids, err := librarydb.New(r.store.Read()).ListRemovalWorkIDs(ctx, librarydb.ListRemovalWorkIDsParams{CategoryID: categoryID, RootIds: roots})
	if err != nil {
		return removed, fmt.Errorf("library: works of library %d: %w", categoryID, err)
	}
	for chunk := range slices.Chunk(ids, removalWorkChunk) {
		works, files, err := r.endWorks(ctx, categoryID, chunk, roots)
		removed.Works += works
		removed.Files += files
		if err != nil {
			return removed, err
		}
	}
	files, err := r.endPaths(ctx, roots)
	removed.Files += files
	if err != nil {
		return removed, err
	}
	if err := r.dropCategoryRows(ctx, categoryID); err != nil {
		return removed, err
	}
	if err := NewRecommendations(r.store).ForgetCategory(ctx, categoryID); err != nil {
		return removed, err
	}
	return removed, nil
}

// RemoveOrphans ends every library the file still names but settings no longer knows; its file records are those on detachedRootIDs, the roots no library uses.
func (r CategoryRemovals) RemoveOrphans(ctx context.Context, liveCategoryIDs, detachedRootIDs []int64) (Removed, error) {
	var total Removed
	// With no library known, settings may not have loaded: nothing is an orphan.
	if len(liveCategoryIDs) == 0 {
		return total, nil
	}
	named, err := librarydb.New(r.store.Read()).ListNamedCategoryIDs(ctx)
	if err != nil {
		return total, fmt.Errorf("library: libraries named in the library file: %w", err)
	}
	for _, id := range named {
		if slices.Contains(liveCategoryIDs, id) {
			continue
		}
		removed, err := r.Remove(ctx, id, detachedRootIDs)
		total.Works += removed.Works
		total.Files += removed.Files
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// endWorks ends one chunk of works in one write: the library's wanted items, the links and files on its roots, then the works nothing holds any more.
func (r CategoryRemovals) endWorks(ctx context.Context, categoryID int64, workIDs []int64, roots string) (works, files int64, err error) {
	list, err := jsonList(workIDs)
	if err != nil {
		return 0, 0, err
	}
	err = r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		paths, err := queries.ListFilePathsOfWorksOnRoots(ctx, librarydb.ListFilePathsOfWorksOnRootsParams{RootIds: roots, WorkIds: list})
		if err != nil {
			return err
		}
		if err := dropPaths(ctx, queries, pathRefs(paths, func(row librarydb.ListFilePathsOfWorksOnRootsRow) (int64, int64) { return row.ID, row.MediaObjectID })); err != nil {
			return err
		}
		files = int64(len(paths))
		if err := queries.DropWantedItemsOfWorks(ctx, librarydb.DropWantedItemsOfWorksParams{CategoryID: categoryID, WorkIds: list}); err != nil {
			return err
		}
		if err := queries.DropRootLinksOfWorks(ctx, librarydb.DropRootLinksOfWorksParams{WorkIds: list, RootIds: roots}); err != nil {
			return err
		}
		gone, err := queries.ListWorksWithoutPresence(ctx, list)
		if err != nil {
			return err
		}
		if len(gone) == 0 {
			return nil
		}
		goneList, err := jsonList(gone)
		if err != nil {
			return err
		}
		if err := queries.ForgetWorksInImports(ctx, goneList); err != nil {
			return err
		}
		if err := queries.ForgetWorksInPackItems(ctx, goneList); err != nil {
			return err
		}
		for _, id := range gone {
			members, err := membersOfWork(ctx, queries, id)
			if err != nil {
				return err
			}
			if err := deleteWorkRow(ctx, queries, id); err != nil {
				return err
			}
			if err := members.refresh(ctx, queries); err != nil {
				return err
			}
		}
		works = int64(len(gone))
		return nil
	})
	if err != nil {
		return 0, 0, fmt.Errorf("library: end works of library %d: %w", categoryID, err)
	}
	return works, files, nil
}

// endPaths ends the file records still on the roots, which no work reached: files nothing identified.
func (r CategoryRemovals) endPaths(ctx context.Context, roots string) (int64, error) {
	var total, after int64
	for {
		rows, err := librarydb.New(r.store.Read()).NextLibraryPathsOnRoots(ctx, librarydb.NextLibraryPathsOnRootsParams{RootIds: roots, AfterID: after, PageSize: mergeChunk})
		if err != nil {
			return total, fmt.Errorf("library: file records on removed roots: %w", err)
		}
		if len(rows) == 0 {
			return total, nil
		}
		after = rows[len(rows)-1].ID
		refs := pathRefs(rows, func(row librarydb.NextLibraryPathsOnRootsRow) (int64, int64) { return row.ID, row.MediaObjectID })
		err = r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			return dropPaths(ctx, librarydb.New(tx), refs)
		})
		if err != nil {
			return total, fmt.Errorf("library: end file records: %w", err)
		}
		total += int64(len(rows))
	}
}

func (r CategoryRemovals) dropCategoryRows(ctx context.Context, categoryID int64) error {
	err := r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		nullable := sql.NullInt64{Int64: categoryID, Valid: true}
		steps := []func() error{
			func() error { return queries.DropCategoryDesiredItems(ctx, categoryID) },
			func() error { return queries.DropCategoryRequests(ctx, nullable) },
			func() error { return queries.DropCategoryCollections(ctx, categoryID) },
			func() error { return queries.ForgetCategoryInImportUnits(ctx, nullable) },
			func() error { return queries.DropCategoryImportSessions(ctx, nullable) },
			func() error { return queries.DropCategoryMoveJobs(ctx, nullable) },
			func() error { return queries.DropCategorySubscriptions(ctx, nullable) },
			func() error { return queries.DropCategoryPeople(ctx, categoryID) },
			func() error { return queries.DropCategoryOrganisations(ctx, categoryID) },
			func() error { return queries.DropCategoryTranscodeItems(ctx, categoryID) },
			func() error { return queries.DropCategoryMediaServerPending(ctx, categoryID) },
			func() error { return queries.DropCategoryCounters(ctx, fmt.Sprintf("category:%d", categoryID)) },
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: end rows of library %d: %w", categoryID, err)
	}
	return nil
}

// pathRef is a file record and the file it points at.
type pathRef struct{ pathID, objectID int64 }

func pathRefs[Row any](rows []Row, ids func(Row) (int64, int64)) []pathRef {
	refs := make([]pathRef, len(rows))
	for i, row := range rows {
		refs[i].pathID, refs[i].objectID = ids(row)
	}
	return refs
}

// dropPaths ends file records and, of the files they pointed at, the ones left without any record; downloads keep their history without the link.
func dropPaths(ctx context.Context, queries *librarydb.Queries, refs []pathRef) error {
	if len(refs) == 0 {
		return nil
	}
	pathIDs, objectIDs := make([]int64, 0, len(refs)), make([]int64, 0, len(refs))
	for _, ref := range refs {
		pathIDs = append(pathIDs, ref.pathID)
		objectIDs = append(objectIDs, ref.objectID)
	}
	paths, err := jsonList(pathIDs)
	if err != nil {
		return err
	}
	objects, err := jsonList(objectIDs)
	if err != nil {
		return err
	}
	if err := queries.ForgetPathsInAcquisitions(ctx, paths); err != nil {
		return err
	}
	if err := queries.DropLibraryPathsByID(ctx, paths); err != nil {
		return err
	}
	if err := queries.ForgetObjectsInAcquisitions(ctx, objects); err != nil {
		return err
	}
	return queries.DropUnpathedMediaObjects(ctx, objects)
}

// jsonList is the id list a json_each query takes.
func jsonList(ids []int64) (string, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "[]", nil
	}
	return string(encoded), nil
}
