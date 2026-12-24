package store

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/fsx"
)

// minBackupsKept is the retention floor regardless of configuration -- "minimum 3
// enforced" (ADR-15) -- so a misconfigured keep value cannot leave the library with
// too little to recover from.
const minBackupsKept = 3

// backupStampLayout matches unusedBackupPath's stamp -- fixed width, so it can be
// sliced out of a name that may carry a "-N" disambiguation suffix after it.
const backupStampLayout = "2006-01-02T15-04-05Z"

// BackupInfo is one backup found on disk.
type BackupInfo struct {
	Path string
	Kind BackupKind
	At   time.Time
	// InBundle says Path is a bundle holding this database, not a copy of it.
	InBundle bool
}

// ListBackups returns every backup for this database in directory, newest first.
func (s *Store) ListBackups(directory string) ([]BackupInfo, error) {
	return ListBackups(s.fs, directory, s.config.Name)
}

// ListBackups is the same listing without a store, because the database recovery is
// restoring cannot be opened. At comes from the name, not the file's mtime: mtime is
// the real filesystem clock, which the clock.Clock seam does not reach.
func ListBackups(fsys fsx.FS, directory, name string) ([]BackupInfo, error) {
	entries, err := fsys.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("store %s: list backups in %q: %w", name, directory, err)
	}

	prefix := name + ".db."
	var found []BackupInfo
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		info, ok := parseBackupName(entry.Name, prefix)
		if !ok {
			continue
		}
		info.Path = filepath.Join(directory, entry.Name)
		found = append(found, info)
	}
	// Path is a deterministic tiebreak for two backups the same second apart --
	// ReadDir's own order is not guaranteed, and ties are routine in a fast test.
	slices.SortFunc(found, func(a, b BackupInfo) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		return strings.Compare(b.Path, a.Path)
	})
	return found, nil
}

// parseBackupName recovers what unusedBackupPath encoded: <name>.db.<kind>.<stamp>,
// optionally followed by "-N" if it disambiguated a same-second collision.
func parseBackupName(name, prefix string) (BackupInfo, bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return BackupInfo{}, false
	}

	for _, kind := range []BackupKind{BackupRotation, BackupPreMigration} {
		stamped, ok := strings.CutPrefix(rest, string(kind)+".")
		if !ok {
			continue
		}
		if len(stamped) < len(backupStampLayout) {
			return BackupInfo{}, false
		}
		at, err := time.Parse(backupStampLayout, stamped[:len(backupStampLayout)])
		if err != nil {
			return BackupInfo{}, false
		}
		suffix := stamped[len(backupStampLayout):]
		if suffix != "" {
			if !strings.HasPrefix(suffix, "-") {
				return BackupInfo{}, false
			}
			disambiguation, err := strconv.Atoi(strings.TrimPrefix(suffix, "-"))
			if err != nil || disambiguation < 1 || strconv.Itoa(disambiguation) != strings.TrimPrefix(suffix, "-") {
				return BackupInfo{}, false
			}
		}
		return BackupInfo{Kind: kind, At: at}, true
	}
	return BackupInfo{}, false
}

// PruneBackups deletes rotation backups beyond keep, oldest first; pre-migration backups are never touched (ADR-15) and keep is raised to minBackupsKept.
func (s *Store) PruneBackups(ctx context.Context, directory string, keep int) ([]string, error) {
	return s.pruneKind(ctx, directory, BackupRotation, func(index int, _ BackupInfo) bool {
		return index >= max(keep, minBackupsKept)
	})
}

// PruneBackupsOlderThan deletes rotation backups taken before cutoff, but never the newest
// minBackupsKept, so a long outage cannot age every backup away.
func (s *Store) PruneBackupsOlderThan(ctx context.Context, directory string, cutoff time.Time) ([]string, error) {
	return s.pruneKind(ctx, directory, BackupRotation, func(index int, backup BackupInfo) bool {
		return index >= minBackupsKept && backup.At.Before(cutoff)
	})
}

// minPreMigrationAge protects a copy taken before a migration: a bad migration is often noticed days later.
const minPreMigrationAge = 7 * 24 * time.Hour

// PrunePreMigration deletes copies taken before a migration beyond the newest keep (at least 1, which
// an older build's refusal points at), except any younger than a week.
func (s *Store) PrunePreMigration(ctx context.Context, directory string, keep int) ([]string, error) {
	now := s.clock.Now()
	return s.pruneKind(ctx, directory, BackupPreMigration, func(index int, backup BackupInfo) bool {
		return index >= max(keep, 1) && now.Sub(backup.At) >= minPreMigrationAge
	})
}

// pruneKind removes each backup of the kind, newest first by index, that remove selects. The newest one that still
// passes its check stays whatever the rule says, so copies that have since gone bad never push it out.
func (s *Store) pruneKind(ctx context.Context, directory string, kind BackupKind, remove func(index int, backup BackupInfo) bool) ([]string, error) {
	all, err := s.ListBackups(directory)
	if err != nil {
		return nil, err
	}
	var ofKind, selected []BackupInfo
	for _, backup := range all {
		if backup.Kind != kind {
			continue
		}
		if remove(len(ofKind), backup) {
			selected = append(selected, backup)
		}
		ofKind = append(ofKind, backup)
	}
	if len(selected) == 0 {
		return nil, nil
	}
	var healthy string
	for _, backup := range ofKind {
		if probe(ctx, Config{Name: s.config.Name, Path: backup.Path, FS: s.fs}, false) == nil {
			healthy = backup.Path
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	// A share that stops answering fails every check for a while: that is no reason to delete.
	if healthy == "" {
		return nil, nil
	}
	var removed []string
	for _, backup := range selected {
		if backup.Path == healthy {
			continue
		}
		if err := s.fs.Remove(backup.Path); err != nil {
			return removed, fmt.Errorf("store %s: remove backup %q: %w", s.config.Name, backup.Path, err)
		}
		removed = append(removed, backup.Path)
	}
	return removed, nil
}
