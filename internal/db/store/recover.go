package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// ErrCorrupt reports a database SQLite will not vouch for. It wraps whatever the
// check actually said, so the log names the first damaged page rather than "corrupt".
var ErrCorrupt = errors.New("store: database is corrupt")

// ErrUnrecoverable reports corruption that no backup in the retention set could
// repair. Refusing to start is preferred over starting with silent data loss (ADR-15).
var ErrUnrecoverable = errors.New("store: no usable backup")

// walSuffixes are the files SQLite keeps beside the database. A stale log left next
// to a restored copy is a second corruption, so Restore clears them.
var walSuffixes = []string{"-wal", "-shm"}

// RecoveryOptions configures OpenChecked.
type RecoveryOptions struct {
	// BackupDir is where restorable copies live. Empty means corruption is fatal
	// rather than recoverable, which is what a database with no backups deserves.
	BackupDir string

	// Deep forces integrity_check on the first pass instead of quick_check.
	Deep bool
}

// RecoveryReport says what OpenChecked had to do. Recovery is loud, never silent
// (ADR-15), and this is what the caller logs and notifies from.
type RecoveryReport struct {
	// Database is which one this is about, so a caller holding several can tell
	// them apart.
	Database string

	// Recovered is false on the ordinary path, where the database checked out.
	Recovered bool

	// CorruptPath is where the damaged file was moved. It is never deleted.
	CorruptPath string

	// From is the backup that was restored, and BackupAt when it was taken --
	// the notification has to say how much history was lost.
	From     string
	BackupAt time.Time

	// Rejected names the backups tried before From, newest first, that were
	// themselves corrupt.
	Rejected []string
}

// HistoryLost is how far behind the restored backup is. Zero when nothing was restored.
func (r RecoveryReport) HistoryLost(now time.Time) time.Duration {
	if !r.Recovered {
		return 0
	}
	return now.Sub(r.BackupAt)
}

// OpenChecked verifies a database and restores a backup over it on failure (ADR-15, section 15.1 step 2), on a throwaway connection because Open fails on a corrupt file before any handle exists.
func OpenChecked(ctx context.Context, c clock.Clock, config Config, options RecoveryOptions) (*Store, RecoveryReport, error) {
	config = config.withDefaults()

	healthy := RecoveryReport{Database: config.Name}

	err := probe(ctx, config, options.Deep)
	if err == nil {
		opened, openErr := Open(ctx, c, config)
		return opened, healthy, openErr
	}
	if !errors.Is(err, ErrCorrupt) {
		return nil, healthy, err
	}
	// quick_check has false positives, so a shallow failure is confirmed before
	// anything is moved aside (ADR-15).
	if !options.Deep {
		confirm := probe(ctx, config, true)
		if confirm == nil {
			opened, openErr := Open(ctx, c, config)
			return opened, healthy, openErr
		}
		if !errors.Is(confirm, ErrCorrupt) {
			return nil, healthy, confirm
		}
	}

	report, err := recoverFromBackup(ctx, c, config, options)
	if err != nil {
		return nil, report, err
	}
	opened, err := Open(ctx, c, config)
	return opened, report, err
}

// restoringSuffix names the copy a backup is unpacked to and checked in, beside the database.
const restoringSuffix = ".restoring"

// recoverFromBackup walks the retention set newest first until one checks out, and only then swaps it for the damaged
// file: a database path left empty would start as a fresh install the next time.
func recoverFromBackup(ctx context.Context, c clock.Clock, config Config, options RecoveryOptions) (RecoveryReport, error) {
	if options.BackupDir == "" {
		return RecoveryReport{Database: config.Name}, fmt.Errorf("store %s: %w: no backup directory configured", config.Name, ErrUnrecoverable)
	}

	backups, err := recoverableBackups(config.FS, options.BackupDir, config.Name)
	if err != nil {
		return RecoveryReport{Database: config.Name}, err
	}
	if len(backups) == 0 {
		return RecoveryReport{Database: config.Name}, fmt.Errorf("store %s: %w: %s holds no backups",
			config.Name, ErrUnrecoverable, options.BackupDir)
	}

	report := RecoveryReport{Database: config.Name}
	staged := config
	staged.Path += restoringSuffix
	defer func() { _ = config.FS.Remove(staged.Path) }()

	for _, backup := range backups {
		if err := restoreBackup(staged, backup); err != nil {
			if backup.InBundle {
				report.Rejected = append(report.Rejected, backup.Path)
				continue
			}
			return report, err
		}
		if err := probe(ctx, staged, true); err != nil {
			if ctx.Err() != nil {
				return report, err
			}
			report.Rejected = append(report.Rejected, backup.Path)
			continue
		}
		corruptPath, err := swapIn(c, config, staged.Path)
		if err != nil {
			return report, err
		}
		report.CorruptPath = corruptPath
		report.Recovered = true
		report.From = backup.Path
		report.BackupAt = backup.At
		return report, nil
	}

	return report, fmt.Errorf("store %s: %w: all %d backups in %s are corrupt too; the damaged database is still at %s",
		config.Name, ErrUnrecoverable, len(backups), options.BackupDir, config.Path)
}

// swapIn moves the damaged database aside and the checked copy into its place, answering where the damaged one went.
func swapIn(c clock.Clock, config Config, checked string) (string, error) {
	corruptPath, err := recycleBin(c, config)
	if err != nil {
		return "", err
	}
	err = removeLog(config.FS, config.Path)
	if err == nil {
		err = config.FS.Rename(checked, config.Path)
	}
	if err != nil {
		err = fmt.Errorf("store %s: put the restored copy in place: %w", config.Name, err)
		return "", errors.Join(err, config.FS.Rename(corruptPath, config.Path))
	}
	return corruptPath, nil
}

// removeLog removes the log files beside a database that was replaced: they belong to the file before it.
func removeLog(fsys fsx.FS, databasePath string) error {
	for _, suffix := range walSuffixes {
		if err := fsys.Remove(databasePath + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("store: remove stale %q: %w", databasePath+suffix, err)
		}
	}
	return nil
}

// recoverableBackups is every single-database backup and every bundle that may hold the database, newest first.
func recoverableBackups(fsys fsx.FS, directory, name string) ([]BackupInfo, error) {
	found, err := ListBackups(fsys, directory, name)
	if err != nil {
		return nil, err
	}
	bundles, err := ListBundles(fsys, directory)
	if err != nil {
		return nil, err
	}
	for _, bundle := range bundles {
		found = append(found, BackupInfo{Path: bundle.Path, Kind: BackupRotation, At: bundle.At, InBundle: true})
	}
	slices.SortStableFunc(found, func(a, b BackupInfo) int { return b.At.Compare(a.At) })
	return found, nil
}

// restoreBackup puts a backup, or the database's member of a bundle, over the database path.
func restoreBackup(config Config, backup BackupInfo) error {
	if !backup.InBundle {
		return Restore(config.FS, backup.Path, config.Path)
	}
	if err := ExtractMember(config.FS, backup.Path, config.Name+".db", config.Path); err != nil {
		return fmt.Errorf("store: restore %q from %q: %w", config.Name, backup.Path, err)
	}
	return removeLog(config.FS, config.Path)
}

// recycle bin moves the database aside as <path>.corrupt.<timestamp>, never deleting
// it. Only the database: the driver discards an unreadable log when probe opens the
// file, so by here there is never one left to move (documentation/internals/database-layout.md).
func recycleBin(c clock.Clock, config Config) (string, error) {
	stamp := strings.ReplaceAll(c.Now().UTC().Format(time.RFC3339), ":", "-")
	corruptPath := fmt.Sprintf("%s.corrupt.%s", config.Path, stamp)
	if _, err := config.FS.Lstat(corruptPath); err == nil {
		return "", fmt.Errorf("store %s: recycle bin target %q already exists", config.Name, corruptPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("store %s: check recycle bin target %q: %w", config.Name, corruptPath, err)
	}

	if err := config.FS.Rename(config.Path, corruptPath); err != nil {
		return "", fmt.Errorf("store %s: recycle bin %q: %w", config.Name, config.Path, err)
	}
	return corruptPath, nil
}

// Restore copies a backup over a database path. The database must not be open --
// SQLite cannot have its file replaced under a live connection, which is why this is
// a package function and not the (*Store).Restore that architecture section 4.5 sketches.
func Restore(fsys fsx.FS, backupPath, databasePath string) error {
	source, err := fsys.Open(backupPath)
	if err != nil {
		return fmt.Errorf("store: open backup %q: %w", backupPath, err)
	}
	defer func() { _ = source.Close() }()

	// Atomic and 0600: a half-copied database must never be openable, and a restored
	// one is no less sensitive than the original (ADR-14, Invariant 68).
	err = fsx.WriteAtomicSecret(fsys, databasePath, func(w io.Writer) error {
		_, copyErr := io.Copy(w, source)
		return copyErr
	})
	if err != nil {
		return fmt.Errorf("store: restore %q to %q: %w", backupPath, databasePath, err)
	}
	// A backup is a VACUUM INTO snapshot with no log of its own, so any log still
	// beside the database belongs to the file that was just replaced.
	return removeLog(fsys, databasePath)
}

// Check runs the integrity pragma against the open database (architecture section 4.5).
func (s *Store) Check(ctx context.Context, deep bool) error {
	return checkOn(ctx, s.read, s.config.Name, deep)
}

// probe checks a database on a connection of its own, without creating it. A file
// that is not there yet is a fresh install, which has nothing to check and nothing
// to recover -- and creating it here would beat createRestricted to its 0600 mode.
func probe(ctx context.Context, config Config, deep bool) error {
	if _, err := config.FS.Stat(config.Path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("store %s: check %s: %w", config.Name, config.Path, err)
	}

	db, err := sql.Open(driverName, fileURI(config.Path))
	if err != nil {
		return fmt.Errorf("store %s: open for integrity check: %w", config.Name, err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	return checkOn(ctx, db, config.Name, deep)
}

// SQLite's primary result codes for a damaged file and for one that is no database.
const (
	sqliteCorrupt = 11
	sqliteNotADB  = 26
)

// checkFailure is a check that could not finish. Only SQLite calling the file damaged is ErrCorrupt: a stop during the
// check, or a disk that failed to answer, must never have the database replaced by an older backup.
func checkFailure(name, pragma string, err error) error {
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		if primary := coded.Code() & 0xff; primary == sqliteCorrupt || primary == sqliteNotADB {
			return fmt.Errorf("store %s: %w: %s: %w", name, ErrCorrupt, pragma, err)
		}
	}
	return fmt.Errorf("store %s: %s: %w", name, pragma, err)
}

// checkOn reports whatever SQLite says that is not the single row "ok". A file too
// damaged to answer the pragma at all is corrupt by the same definition.
func checkOn(ctx context.Context, db *sql.DB, name string, deep bool) error {
	pragma := "PRAGMA quick_check"
	if deep {
		pragma = "PRAGMA integrity_check"
	}

	rows, err := db.QueryContext(ctx, pragma)
	if err != nil {
		return checkFailure(name, pragma, err)
	}
	defer func() { _ = rows.Close() }()

	var findings []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return checkFailure(name, pragma, err)
		}
		if line != "ok" {
			findings = append(findings, line)
		}
	}
	if err := rows.Err(); err != nil {
		return checkFailure(name, pragma, err)
	}
	if len(findings) > 0 {
		return fmt.Errorf("store %s: %w: %s reported %s", name, ErrCorrupt, pragma, strings.Join(findings, "; "))
	}
	return nil
}
