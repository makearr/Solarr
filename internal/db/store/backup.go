package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/fsx"
)

// maxBackupDisambiguation caps the search for an unused backup name.
const maxBackupDisambiguation = 100

// BackupKind says why a backup was taken. Pre-migration backups are kept outside
// the rotation and never counted against retention (ADR-15), so it has to survive
// a restart in the filename -- there is nowhere else it is recorded.
type BackupKind string

const (
	// BackupRotation is a routine backup, subject to retention.
	BackupRotation BackupKind = "rotation"
	// BackupPreMigration runs unconditionally before every schema migration
	// (Invariant 7) and is kept outside the rotation.
	BackupPreMigration BackupKind = "premigration"
)

// DamagedSuffix ends the name of a copy that failed its check, or of the note left when none could be made. Such a
// file is kept, and is never listed as a backup, restored or counted by retention.
const DamagedSuffix = ".damaged"

// sourceCheckBudget bounds the check of the live database before it is copied; the copy is checked whatever it says.
const sourceCheckBudget = 2 * time.Minute

// Backup writes a consistent copy of the database into directory and returns its path. A copy of a database that fails
// quick_check, or that fails it itself, is kept under DamagedSuffix and answered as ErrCorrupt.
func (s *Store) Backup(ctx context.Context, directory string, kind BackupKind) (string, error) {
	if !filepath.IsAbs(directory) {
		return "", fmt.Errorf("store %s: backup directory %q must be absolute", s.config.Name, directory)
	}
	if kind != BackupRotation && kind != BackupPreMigration {
		return "", fmt.Errorf("store %s: unsupported backup kind %q", s.config.Name, kind)
	}

	sourceErr := s.checkSource(ctx)
	var path string
	err := s.copyOut(ctx, func() (string, error) {
		var err error
		path, err = s.unusedBackupPath(directory, kind)
		return path, err
	})
	if err != nil {
		err = fmt.Errorf("store %s: backup to %q: %w", s.config.Name, path, err)
		if path != "" && damageReported(err) {
			note := fsx.WriteAtomicSecret(s.fs, path+DamagedSuffix, func(w io.Writer) error {
				_, writeErr := io.WriteString(w, err.Error()+"\n")
				return writeErr
			})
			return "", errors.Join(fmt.Errorf("%w: %w", ErrCorrupt, err), note)
		}
		return "", err
	}
	damage := probe(ctx, Config{Name: s.config.Name, Path: path, FS: s.fs}, false)
	if damage != nil && !errors.Is(damage, ErrCorrupt) {
		return "", errors.Join(damage, s.fs.Remove(path)) // an unchecked copy would be listed as a sound one
	}
	if damage == nil {
		damage = sourceErr
	}
	if damage != nil {
		if err := s.fs.Rename(path, path+DamagedSuffix); err != nil {
			return "", errors.Join(damage, err)
		}
		return "", fmt.Errorf("store %s: the backup is kept as %s: %w", s.config.Name, path+DamagedSuffix, damage)
	}
	return path, nil
}

// checkSource answers the damage quick_check finds in the live database. A check that could not finish says nothing.
func (s *Store) checkSource(ctx context.Context) error {
	bounded, cancel := context.WithTimeout(ctx, sourceCheckBudget)
	defer cancel()
	err := s.Check(bounded, false)
	if err == nil || errors.Is(err, ErrCorrupt) {
		return err
	}
	s.logger.Warn("database not checked before its backup", slog.Any("error", err))
	return nil
}

// damageReported says SQLite itself called the file damaged.
func damageReported(err error) bool {
	var coded interface{ Code() int }
	if !errors.As(err, &coded) {
		return false
	}
	primary := coded.Code() & 0xff
	return primary == sqliteCorrupt || primary == sqliteNotADB
}

// SnapshotTo writes a consistent copy of the database to path, which must not exist. Writes go on meanwhile.
func (s *Store) SnapshotTo(ctx context.Context, path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("store %s: snapshot path %q must be absolute", s.config.Name, path)
	}
	if err := s.copyOut(ctx, func() (string, error) { return path, nil }); err != nil {
		return fmt.Errorf("store %s: snapshot to %q: %w", s.config.Name, path, err)
	}
	return nil
}

// copyOut writes the copy VACUUM INTO makes of one read snapshot, outside the write queue: it reads under an ordinary read
// transaction and writes only the new file. choose runs under the lock, so simultaneous callers do not pick one name.
func (s *Store) copyOut(ctx context.Context, choose func() (string, error)) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	path, err := choose()
	if err != nil {
		return err
	}
	if s.copyHook != nil {
		s.copyHook()
	}
	// VACUUM INTO refuses to overwrite, which is the behaviour we want; the name is chosen rather than relying on that refusal.
	_, err = s.fs.Lstat(path)
	free := errors.Is(err, fs.ErrNotExist)
	if _, err := s.backupConn.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		if free {
			_ = s.fs.Remove(path) // half a copy would be listed as a backup
		}
		return err
	}
	// SQLite creates the copy with the umask's mode; it carries what the live file's 0600 protects.
	return s.fs.Chmod(path, 0o600)
}

// unusedBackupPath finds a free name (ADR-2) with the kind embedded (<name>.db.<kind>.<timestamp>[-N]) so retention can tell pre-migration from rotation backups after a restart.
func (s *Store) unusedBackupPath(directory string, kind BackupKind) (string, error) {
	stamp := strings.ReplaceAll(s.clock.Now().UTC().Format("2006-01-02T15:04:05Z"), ":", "-")
	base := filepath.Join(directory, fmt.Sprintf("%s.db.%s.%s", s.config.Name, kind, stamp))

	for attempt := range maxBackupDisambiguation {
		candidate := base
		if attempt > 0 {
			candidate = fmt.Sprintf("%s-%d", base, attempt)
		}
		_, err := s.fs.Lstat(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("store %s: check backup path %q: %w", s.config.Name, candidate, err)
		}
	}
	return "", fmt.Errorf("store %s: %d backups already exist for this second in %q",
		s.config.Name, maxBackupDisambiguation, directory)
}
