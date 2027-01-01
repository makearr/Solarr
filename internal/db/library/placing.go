package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// Placings is the journal of files an import is placing: written ahead of each file, gone with the unit's decision, so
// what a stopped process leaves here is exactly what the next one takes back.
type Placings struct{ store *store.Store }

// NewPlacings builds it over an open library store.
func NewPlacings(opened *store.Store) Placings { return Placings{store: opened} }

// PlacingFile is one file about to be placed, or left behind by a stop.
type PlacingFile struct {
	Run        string
	SourcePath string
	DestPath   string
	// RootFolderID and RelPath are where the catalogue knows DestPath; 0 and "" outside every root.
	RootFolderID int64
	RelPath      string
	SizeBytes    int64
	QuickHash    string
	// PathKnown is a path the catalogue held before the import, as a missing file; only read.
	PathKnown bool
}

// PlacingMadeKind is what kind of row an import created.
type PlacingMadeKind string

// The rows an import creates for the files it places.
const (
	PlacingMadeWork    PlacingMadeKind = "work"
	PlacingMadeEdition PlacingMadeKind = "edition"
	PlacingMadeItem    PlacingMadeKind = "item"
)

// PlacingMade is one row an import created while placing.
type PlacingMade struct {
	Run    string
	Kind   PlacingMadeKind
	ID     int64
	WorkID int64
}

type placingRunKey struct{}

type placingRecordKey struct{}

// WithPlacingRun makes every work, edition and wanted item created under ctx part of the run's journal.
func WithPlacingRun(ctx context.Context, run string) context.Context {
	return context.WithValue(ctx, placingRunKey{}, run)
}

// RecordingPlacing is ctx for the write of the run's decisions: the transaction that records them ends its journal.
func RecordingPlacing(ctx context.Context) context.Context {
	return context.WithValue(ctx, placingRecordKey{}, true)
}

func placingRunOf(ctx context.Context) string {
	run, _ := ctx.Value(placingRunKey{}).(string)
	return run
}

// noteMade journals a created row in the transaction that creates it; outside an import's placing it does nothing.
func noteMade(ctx context.Context, queries *librarydb.Queries, kind PlacingMadeKind, id, workID int64) error {
	run := placingRunOf(ctx)
	if run == "" {
		return nil
	}
	if err := queries.InsertPlacingMade(ctx, librarydb.InsertPlacingMadeParams{Run: run, Kind: string(kind), MadeID: id, WorkID: workID}); err != nil {
		return fmt.Errorf("journal the %s %d: %w", kind, id, err)
	}
	return nil
}

// endPlacing removes the run's journal when ctx is the one its decisions are recorded under.
func endPlacing(ctx context.Context, queries *librarydb.Queries) error {
	recording, _ := ctx.Value(placingRecordKey{}).(bool)
	run := placingRunOf(ctx)
	if !recording || run == "" {
		return nil
	}
	return deletePlacingRun(ctx, queries, run)
}

func deletePlacingRun(ctx context.Context, queries *librarydb.Queries, run string) error {
	if err := queries.DeletePlacingFiles(ctx, run); err != nil {
		return fmt.Errorf("end the placing journal: %w", err)
	}
	if err := queries.DeletePlacingMadeOfRun(ctx, run); err != nil {
		return fmt.Errorf("end the placing journal: %w", err)
	}
	return nil
}

// Forget empties the journal: in a library restored from a backup it speaks of an import that has long gone on.
func (p Placings) Forget(ctx context.Context) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteAllPlacingFiles(ctx); err != nil {
			return err
		}
		return queries.DeleteAllPlacingMade(ctx)
	})
	if err != nil {
		return fmt.Errorf("library: forget the placing journal: %w", err)
	}
	return nil
}

// Intend journals a file before it is placed.
func (p Placings) Intend(ctx context.Context, file PlacingFile) error {
	err := p.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).InsertPlacingFile(ctx, librarydb.InsertPlacingFileParams{
			Run: file.Run, DestPath: file.DestPath, SourcePath: file.SourcePath, RootFolderID: file.RootFolderID, RelPath: file.RelPath,
			SizeBytes: file.SizeBytes, QuickHash: file.QuickHash,
		})
	})
	if err != nil {
		return fmt.Errorf("library: journal the placing of %s: %w", file.DestPath, err)
	}
	return nil
}

// Withdraw forgets a file that was not placed after all.
func (p Placings) Withdraw(ctx context.Context, run, destPath string) error {
	err := p.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeletePlacingFile(ctx, librarydb.DeletePlacingFileParams{Run: run, DestPath: destPath})
	})
	if err != nil {
		return fmt.Errorf("library: withdraw the placing of %s: %w", destPath, err)
	}
	return nil
}

// List answers everything journalled: the files being placed or left behind, and the rows created for them.
func (p Placings) List(ctx context.Context) ([]PlacingFile, []PlacingMade, error) {
	queries := librarydb.New(p.store.Read())
	fileRows, err := queries.ListPlacingFiles(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("library: read the placing journal: %w", err)
	}
	madeRows, err := queries.ListPlacingMade(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("library: read the placing journal: %w", err)
	}
	files := make([]PlacingFile, len(fileRows))
	for index, row := range fileRows {
		files[index] = PlacingFile{
			Run: row.Run, SourcePath: row.SourcePath, DestPath: row.DestPath, RootFolderID: row.RootFolderID, RelPath: row.RelPath,
			SizeBytes: row.SizeBytes, QuickHash: row.QuickHash, PathKnown: row.PathKnown != 0,
		}
	}
	made := make([]PlacingMade, len(madeRows))
	for index, row := range madeRows {
		made[index] = PlacingMade{Run: row.Run, Kind: PlacingMadeKind(row.Kind), ID: row.MadeID, WorkID: row.WorkID}
	}
	return files, made, nil
}

// TakenBack records that a file is out of the library again: its path leaves the catalogue, with its object when that
// was the only path, the works it counted for are recounted, and its journal line goes, all in one transaction. A path
// the catalogue held before the import is missing again instead.
func (p Placings) TakenBack(ctx context.Context, file PlacingFile) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := p.uncatalogue(ctx, queries, file); err != nil {
			return err
		}
		return queries.DeletePlacingFile(ctx, librarydb.DeletePlacingFileParams{Run: file.Run, DestPath: file.DestPath})
	})
	if err != nil {
		return fmt.Errorf("library: take %s off the catalogue: %w", file.DestPath, err)
	}
	return nil
}

func (p Placings) uncatalogue(ctx context.Context, queries *librarydb.Queries, file PlacingFile) error {
	if file.RootFolderID == 0 {
		return nil
	}
	held, err := queries.GetPathByLocation(ctx, librarydb.GetPathByLocationParams{RootFolderID: file.RootFolderID, RelPath: file.RelPath})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	works, err := queries.ListWorkIDsOfObject(ctx, held.MediaObjectID)
	if err != nil {
		return err
	}
	now := p.store.Now()
	if file.PathKnown {
		if err := queries.MarkLibraryPathMissing(ctx, librarydb.MarkLibraryPathMissingParams{MissingSince: sql.NullInt64{Int64: now.Unix(), Valid: true}, ID: held.ID}); err != nil {
			return err
		}
	} else {
		paths, err := queries.ListPathsForObject(ctx, held.MediaObjectID)
		if err != nil {
			return err
		}
		if len(paths) == 1 {
			err = queries.DeleteMediaObject(ctx, held.MediaObjectID)
		} else {
			err = queries.DeleteLibraryPath(ctx, held.ID)
		}
		if err != nil {
			return err
		}
	}
	for _, workID := range works {
		if err := recomputeWorkItemsTx(ctx, queries, workID, now); err != nil {
			return err
		}
	}
	return nil
}

// Release gives back one row an import created, unless a file or a person holds it by now, and its journal line.
func (p Placings) Release(ctx context.Context, made PlacingMade) error {
	var err error
	switch made.Kind {
	case PlacingMadeWork:
		err = p.releaseWork(ctx, made)
	case PlacingMadeEdition:
		err = p.releaseEdition(ctx, made)
	case PlacingMadeItem:
		err = NewImportSessions(p.store).DeleteCreatedItem(ctx, made.WorkID, made.ID)
	}
	if err != nil {
		return err
	}
	err = p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).DeletePlacingMade(ctx, librarydb.DeletePlacingMadeParams{Run: made.Run, Kind: string(made.Kind), MadeID: made.ID})
	})
	if err != nil {
		return fmt.Errorf("library: end the journal of %s %d: %w", made.Kind, made.ID, err)
	}
	return nil
}

// releaseWork deletes a work nothing but the import wanted; its items and editions go with it.
func (p Placings) releaseWork(ctx context.Context, made PlacingMade) error {
	err := p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		held, err := queries.WorkHasItemOfOthers(ctx, librarydb.WorkHasItemOfOthersParams{WorkID: made.ID, Run: made.Run})
		if err != nil || held != 0 {
			return err
		}
		_, err = releaseUnplacedWorkTx(ctx, queries, made.ID)
		return err
	})
	if err != nil {
		return fmt.Errorf("library: release unplaced work %d: %w", made.ID, err)
	}
	return nil
}

// releaseEdition leaves an edition of another work alone: an edition's id can be given out again after a delete.
func (p Placings) releaseEdition(ctx context.Context, made PlacingMade) error {
	edition, err := librarydb.New(p.store.Read()).GetEdition(ctx, made.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && edition.WorkID != made.WorkID {
		return nil
	}
	if err != nil {
		return fmt.Errorf("library: read edition %d: %w", made.ID, err)
	}
	_, err = NewIdentity(p.store).ReleaseUnplacedEdition(ctx, made.ID)
	return err
}
