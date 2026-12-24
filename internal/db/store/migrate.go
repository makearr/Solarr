package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
)

var (
	// ErrMigrationChanged reports a migration whose SQL differs from what was applied (§4.4).
	ErrMigrationChanged = errors.New("store: applied migration has been modified")

	// ErrPrefixCollision reports two owners claiming overlapping table prefixes.
	ErrPrefixCollision = errors.New("store: table prefix collides with another owner")

	// ErrPrefixViolation reports an owner creating a table outside its reserved
	// prefix, which is how one plugin ends up owning another's data.
	ErrPrefixViolation = errors.New("store: table is outside its owner's reserved prefix")

	// ErrPredatesBaseline reports a database partway through the migrations a baseline squashed,
	// which no longer exist to finish it.
	ErrPredatesBaseline = errors.New("store: database predates the squashed baseline migration")

	// ErrDatabaseNewer reports a database a newer build migrated, opened by an older one that would
	// run its queries against a schema it does not know.
	ErrDatabaseNewer = errors.New("store: database was migrated by a newer build")

	// ErrBackupDirRequired reports migrations attempted with nowhere to back up to (Invariant 7,
	// ADR-15).
	ErrBackupDirRequired = errors.New("store: a backup directory is required before migrating")
)

// CoreOwner is the schema owner for Solarr itself. It reserves no prefix,
// because core tables are the unprefixed ones.
const CoreOwner = "core"

// Migration is one forward-only schema change (§4.4, ADR-15).
type Migration struct {
	Version int
	Up      string
	// DisablesForeignKeys runs Up with enforcement suspended for table rebuilds ALTER TABLE cannot express; migrations.load sets it from a marker comment so the checksum covers it.
	DisablesForeignKeys bool
	// Replaces marks a baseline: the checksum of the last migration it squashed, so a database that
	// applied that one is already at this schema. Empty for every ordinary migration.
	Replaces string
}

// Owner is a component that owns part of the schema: core, or a plugin.
type Owner struct {
	// Name is "core", "media.tv", "feature.health".
	Name string
	// TablePrefix reserves a namespace: "tv_" belongs to media.tv. Empty means
	// unrestricted and is only valid for core.
	TablePrefix string
	Migrations  []Migration
}

const schemaMigrationDDL = `
CREATE TABLE IF NOT EXISTS schema_migration (
  owner       TEXT    NOT NULL,
  version     INTEGER NOT NULL,
  checksum    TEXT    NOT NULL,
  applied_at  INTEGER NOT NULL,
  PRIMARY KEY (owner, version)
) WITHOUT ROWID`

// Migrate applies every owner's pending migrations, in version order per owner (§4.4),
// then refreshes the planner statistics: they go stale when a migration fills a table, and
// a process killed before shutdown never ran the shutdown pass.
func Migrate(ctx context.Context, s *Store, backupDirectory string, owners ...Owner) error {
	if err := applyPending(ctx, s, backupDirectory, owners); err != nil {
		return err
	}
	return s.Analyze(ctx)
}

func applyPending(ctx context.Context, s *Store, backupDirectory string, owners []Owner) error {
	if err := validateOwners(owners); err != nil {
		return err
	}
	if err := s.ensureMigrationTable(ctx); err != nil {
		return err
	}

	pending, err := s.pendingMigrations(ctx, owners, backupDirectory)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}

	if backupDirectory == "" {
		return fmt.Errorf("%w: %d migrations pending on %s", ErrBackupDirRequired, len(pending), s.config.Name)
	}
	backupPath, err := s.Backup(ctx, backupDirectory, BackupPreMigration)
	if err != nil {
		return fmt.Errorf("pre-migration backup: %w", err)
	}
	s.logger.Info("backed up before migrating",
		slog.String("path", backupPath), slog.Int("pending", len(pending)))

	for _, step := range pending {
		if err := s.applyMigration(ctx, step); err != nil {
			return fmt.Errorf("migrate %s to version %d (restore %s to undo): %w",
				step.owner.Name, step.migration.Version, backupPath, err)
		}
	}
	return nil
}

type pendingMigration struct {
	owner     Owner
	migration Migration
}

// validateOwners enforces the registration-time rules: unique owner names, non-overlapping
// prefixes, and versions that are unique and ordered within an owner.
func validateOwners(owners []Owner) error {
	seenNames := make(map[string]bool, len(owners))
	for _, owner := range owners {
		if owner.Name == "" {
			return errors.New("store: migration owner has no name")
		}
		if seenNames[owner.Name] {
			return fmt.Errorf("store: duplicate migration owner %q", owner.Name)
		}
		seenNames[owner.Name] = true

		if owner.TablePrefix == "" && owner.Name != CoreOwner {
			return fmt.Errorf("store: owner %q must reserve a table prefix", owner.Name)
		}

		seenVersions := make(map[int]bool, len(owner.Migrations))
		lowest := 0
		for _, migration := range owner.Migrations {
			if lowest == 0 || migration.Version < lowest {
				lowest = migration.Version
			}
		}
		for _, migration := range owner.Migrations {
			if migration.Replaces != "" && migration.Version != lowest {
				return fmt.Errorf("store: owner %q has a baseline at version %d above version %d",
					owner.Name, migration.Version, lowest)
			}
			if migration.Version <= 0 {
				return fmt.Errorf("store: owner %q has migration version %d; versions start at 1",
					owner.Name, migration.Version)
			}
			if seenVersions[migration.Version] {
				return fmt.Errorf("store: owner %q has two migrations at version %d",
					owner.Name, migration.Version)
			}
			seenVersions[migration.Version] = true
		}
	}

	for i, first := range owners {
		for _, second := range owners[i+1:] {
			if first.TablePrefix == "" || second.TablePrefix == "" {
				continue
			}
			if strings.HasPrefix(first.TablePrefix, second.TablePrefix) ||
				strings.HasPrefix(second.TablePrefix, first.TablePrefix) {
				return fmt.Errorf("%w: %q reserves %q and %q reserves %q",
					ErrPrefixCollision, first.Name, first.TablePrefix, second.Name, second.TablePrefix)
			}
		}
	}
	return nil
}

func (s *Store) ensureMigrationTable(ctx context.Context) error {
	return s.Write(ctx, PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, schemaMigrationDDL)
		return err
	})
}

// pendingMigrations returns what has not been applied, verifying the checksum of
// everything that has.
func (s *Store) pendingMigrations(ctx context.Context, owners []Owner, backupDirectory string) ([]pendingMigration, error) {
	applied, err := s.appliedChecksums(ctx)
	if err != nil {
		return nil, err
	}
	pending, err := planMigrations(applied, owners)
	if errors.Is(err, ErrDatabaseNewer) {
		return nil, fmt.Errorf("%w; start the newer build again%s", err, s.restoreHint(backupDirectory))
	}
	return pending, err
}

// planMigrations is what a database with the applied checksums still lacks, or why these owners cannot open it.
func planMigrations(applied map[migrationKey]string, owners []Owner) ([]pendingMigration, error) {
	var pending []pendingMigration
	for _, owner := range owners {
		sorted := append([]Migration(nil), owner.Migrations...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Version < sorted[j].Version })

		for _, migration := range sorted {
			key := migrationKey{owner: owner.Name, version: migration.Version}
			checksum := checksumOf(migration.Up)

			previous, wasApplied := applied[key]
			if !wasApplied {
				if migration.Replaces != "" && appliedBelow(applied, owner.Name, migration.Version) {
					return nil, fmt.Errorf("%w: %s has migrations below version %d applied but not %d itself",
						ErrPredatesBaseline, owner.Name, migration.Version, migration.Version)
				}
				pending = append(pending, pendingMigration{owner: owner, migration: migration})
				continue
			}
			if previous != checksum && previous != migration.Replaces {
				return nil, fmt.Errorf("%w: %s version %d was applied as %s but is now %s",
					ErrMigrationChanged, owner.Name, migration.Version, previous[:12], checksum[:12])
			}
		}
		if newest := highestAppliedAbove(applied, owner.Name, sorted); newest > 0 {
			return nil, fmt.Errorf("%w: %s is at version %d, this build knows up to %d",
				ErrDatabaseNewer, owner.Name, newest, sorted[len(sorted)-1].Version)
		}
	}
	return pending, nil
}

// highestAppliedAbove is the highest version recorded for owner beyond the last migration this build knows, or 0.
func highestAppliedAbove(applied map[migrationKey]string, owner string, known []Migration) int {
	last := 0
	if len(known) > 0 {
		last = known[len(known)-1].Version
	}
	highest := 0
	for key := range applied {
		if key.owner == owner && key.version > last {
			highest = max(highest, key.version)
		}
	}
	return highest
}

// restoreHint names the newest copy taken before a migration, which is what going back to an older build needs.
func (s *Store) restoreHint(backupDirectory string) string {
	if backupDirectory == "" {
		return ""
	}
	backups, err := s.ListBackups(backupDirectory)
	if err != nil {
		return ""
	}
	for _, backup := range backups {
		if backup.Kind == BackupPreMigration {
			return " or restore the pre-migration copy " + backup.Path
		}
	}
	return ""
}

func appliedBelow(applied map[migrationKey]string, owner string, version int) bool {
	for key := range applied {
		if key.owner == owner && key.version < version {
			return true
		}
	}
	return false
}

type migrationKey struct {
	owner   string
	version int
}

func (s *Store) appliedChecksums(ctx context.Context) (map[migrationKey]string, error) {
	applied, err := readChecksums(ctx, s.read)
	if err != nil {
		return nil, fmt.Errorf("store %s: %w", s.config.Name, err)
	}
	return applied, nil
}

func readChecksums(ctx context.Context, db *sql.DB) (map[migrationKey]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT owner, version, checksum FROM schema_migration")
	if err != nil {
		return nil, fmt.Errorf("read schema_migration: %w", err)
	}
	defer func() { _ = rows.Close() }()

	applied := make(map[migrationKey]string)
	for rows.Next() {
		var key migrationKey
		var checksum string
		if err := rows.Scan(&key.owner, &key.version, &checksum); err != nil {
			return nil, fmt.Errorf("scan schema_migration: %w", err)
		}
		applied[key] = checksum
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schema_migration: %w", err)
	}
	return applied, nil
}

// applyMigration runs one migration and records it in the same transaction, so
// a crash cannot leave the schema changed but unrecorded.
func (s *Store) applyMigration(ctx context.Context, step pendingMigration) error {
	before, err := s.tableNames(ctx)
	if err != nil {
		return err
	}

	runner := runInTransaction
	if step.migration.DisablesForeignKeys {
		runner = runWithForeignKeysDisabled
	}

	op := newWriteOp(ctx, PrioInteractive, s.clock.Now(), func(ctx context.Context, db *sql.DB) error {
		return runner(ctx, db, s.config.Name, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, step.migration.Up); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx,
				"INSERT INTO schema_migration (owner, version, checksum, applied_at) VALUES (?, ?, ?, ?)",
				step.owner.Name, step.migration.Version, checksumOf(step.migration.Up), s.clock.Now().Unix())
			return err
		})
	})
	// A migration creating an index over an existing library is the one write
	// that is legitimately unbounded, and it runs before the API is serving.
	op.exemptFromBudget = true

	if err := s.queue.push(op); err != nil {
		return fmt.Errorf("store %s: %w", s.config.Name, err)
	}
	if err := <-op.result; err != nil {
		return err
	}

	return s.verifyPrefix(ctx, step.owner, before)
}

// verifyPrefix checks the tables a migration created against the owner's reserved namespace.
func (s *Store) verifyPrefix(ctx context.Context, owner Owner, before map[string]bool) error {
	if owner.TablePrefix == "" {
		return nil
	}
	after, err := s.tableNames(ctx)
	if err != nil {
		return err
	}
	for name := range after {
		if before[name] || strings.HasPrefix(name, owner.TablePrefix) {
			continue
		}
		return fmt.Errorf("%w: %q created %q, which is outside %q",
			ErrPrefixViolation, owner.Name, name, owner.TablePrefix)
	}
	return nil
}

func (s *Store) tableNames(ctx context.Context) (map[string]bool, error) {
	rows, err := s.read.QueryContext(ctx,
		"SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return nil, fmt.Errorf("store %s: list tables: %w", s.config.Name, err)
	}
	defer func() { _ = rows.Close() }()

	names := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("store %s: scan table name: %w", s.config.Name, err)
		}
		names[name] = true
	}
	return names, rows.Err()
}

func checksumOf(sqlText string) string {
	sum := sha256.Sum256([]byte(sqlText))
	return hex.EncodeToString(sum[:])
}
