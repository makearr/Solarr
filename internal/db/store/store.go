// Package store owns database access: one write connection and a read pool per
// file (ADR-3), with every PRAGMA applied per connection (ADR-2).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Defaults from §14. Every one is overridable through config.yml.
const (
	defaultReadPoolSize = 4
	defaultBusyTimeout  = 15 * time.Second
	defaultPageSize     = 4096
	defaultCacheSizeKB  = 65536
	defaultWriteWarn    = 50 * time.Millisecond
	defaultWriteHard    = 2 * time.Second
	// testWriteCeiling fails any test run over this, whatever the test wired: ten times the budget, so load cannot trip it.
	testWriteCeiling = 10 * defaultWriteHard
	// Measured: a 200-row import batch settles the log at about 1.7 MB at this
	// interval, against 10 MB and climbing with no checkpoint at all.
	defaultCheckpointEveryCommits = 64
	// Where a checkpoint switches from copying frames to rewinding the file, which
	// waits for readers. Four times SQLite's own 1000-page threshold.
	defaultLogSizeLimitBytes = 16 << 20
	// Reads map the file instead of copying pages through read(); databases are on local disk by design (settled.md).
	defaultMmapSizeBytes = 256 << 20
	// The checkpointer walks the log rather than querying, so a reader's cache would
	// be a megabyte per database of nothing (documentation/internals/database-layout.md).
	checkpointCacheSizeKB = 2048
)

// ErrClosed reports use of a store that has been closed.
var ErrClosed = errors.New("store: closed")

// Config describes one database file.
type Config struct {
	// Name identifies the database in logs and metrics: "library", "settings",
	// "jobs", "history".
	Name string
	Path string

	ReadPoolSize int
	BusyTimeout  time.Duration
	// PageSize is applied at creation only and cannot be changed later without
	// a full VACUUM (ADR-22).
	PageSize    int
	CacheSizeKB int

	// WriteWarn logs a transaction that runs long; WriteHard is the ceiling
	// Invariant 2 is measured against.
	WriteWarn time.Duration
	WriteHard time.Duration

	// CheckpointEveryCommits is how many transactions pass before the writer folds
	// the log back in. Automatic checkpointing is off, so nothing else does it.
	CheckpointEveryCommits int

	// LogSizeLimitBytes is where a checkpoint starts rewinding the log rather than
	// only copying out of it, and the size SQLite trims the log file back to when it restarts.
	LogSizeLimitBytes int64

	// MmapSizeBytes is how much of the file reads map instead of copying.
	MmapSizeBytes int64

	// OnBudgetExceeded is called when a transaction passes WriteHard (Invariant 2).
	OnBudgetExceeded func(TransactionReport)

	// Logger defaults to slog.Default.
	Logger *slog.Logger

	// FS defaults to the real filesystem. It is used for backup bookkeeping —
	// the database itself is written by SQLite, not through here.
	FS fsx.FS
}

func (c Config) withDefaults() Config {
	if c.ReadPoolSize <= 0 {
		c.ReadPoolSize = defaultReadPoolSize
	}
	if c.BusyTimeout <= 0 {
		c.BusyTimeout = defaultBusyTimeout
	}
	if c.PageSize <= 0 {
		c.PageSize = defaultPageSize
	}
	if c.CacheSizeKB <= 0 {
		c.CacheSizeKB = defaultCacheSizeKB
	}
	if c.WriteWarn <= 0 {
		c.WriteWarn = defaultWriteWarn
	}
	if c.WriteHard <= 0 {
		c.WriteHard = defaultWriteHard
	}
	if c.CheckpointEveryCommits <= 0 {
		c.CheckpointEveryCommits = defaultCheckpointEveryCommits
	}
	if c.LogSizeLimitBytes <= 0 {
		c.LogSizeLimitBytes = defaultLogSizeLimitBytes
	}
	if c.MmapSizeBytes <= 0 {
		c.MmapSizeBytes = defaultMmapSizeBytes
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.FS == nil {
		c.FS = fsx.NewOS()
	}
	return c
}

// Store is one database file. Reads go through a pool; writes go through the
// single write connection, and later through the priority queue in front of it.
type Store struct {
	config Config
	clock  clock.Clock

	// write has MaxOpenConns(1) and is owned by the writer goroutine. One writer
	// per file is what prevents SQLITE_BUSY storms (ADR-3, Invariant 1).
	write *sql.DB
	read  *sql.DB

	// checkpointConn exists so a checkpoint runs beside the writer instead of in
	// front of it. It never opens a transaction, so ADR-3's single writer stands.
	checkpointConn *sql.DB
	// backupConn runs VACUUM INTO and the integrity check: both only read the database, so they stay off the writer.
	// A long read pins the log, so checkpoints wait for it. backupMu keeps it to one copy at a time.
	backupConn *sql.DB
	backupMu   sync.Mutex
	// copyHook runs inside a copy, for a test that must hold one open.
	copyHook         func()
	checkpointWanted chan struct{}
	checkpointerDone chan struct{}
	// Held by whichever of the two paths is checkpointing. Without it they contend
	// for SQLite's checkpointer lock, and the writer's half-finishes -- which is the
	// half that has to complete for the log to rewind.
	checkpointMu sync.Mutex

	logger     *slog.Logger
	fs         fsx.FS
	queue      *writeQueue
	writerDone chan struct{}

	writesRun atomic.Int64

	// Owned by the writer goroutine, so it needs no lock.
	commitsSinceCheckpoint int
}

// Open opens a database file, creating it if absent, and verifies that the
// PRAGMAs actually took effect rather than trusting the DSN.
func Open(ctx context.Context, c clock.Clock, config Config) (*Store, error) {
	config = config.withDefaults()
	if !filepath.IsAbs(config.Path) {
		return nil, fmt.Errorf("store %s: path %q must be absolute", config.Name, config.Path)
	}

	// Created before the driver can, so it never exists world-readable.
	if err := createRestricted(config); err != nil {
		return nil, err
	}

	// Settle the page size before anything makes this a WAL database.
	if err := ensurePageSize(ctx, config); err != nil {
		return nil, err
	}

	write, err := sql.Open(driverName, buildDSN(config, config.CacheSizeKB, true))
	if err != nil {
		return nil, fmt.Errorf("store %s: open write handle: %w", config.Name, err)
	}
	write.SetMaxOpenConns(1)
	write.SetMaxIdleConns(1)
	write.SetConnMaxLifetime(0) // a pooled connection carries the PRAGMAs; recycling costs and gains nothing

	read, err := sql.Open(driverName, buildDSN(config, config.CacheSizeKB, false))
	if err != nil {
		_ = write.Close()
		return nil, fmt.Errorf("store %s: open read pool: %w", config.Name, err)
	}
	read.SetMaxOpenConns(config.ReadPoolSize)
	read.SetMaxIdleConns(config.ReadPoolSize)
	read.SetConnMaxLifetime(0)

	checkpointConn, err := sql.Open(driverName, buildDSN(config, checkpointCacheSizeKB, false))
	if err != nil {
		_ = write.Close()
		_ = read.Close()
		return nil, fmt.Errorf("store %s: open checkpoint handle: %w", config.Name, err)
	}
	checkpointConn.SetMaxOpenConns(1)
	checkpointConn.SetMaxIdleConns(1)
	checkpointConn.SetConnMaxLifetime(0)

	backupConn, err := sql.Open(driverName, buildDSN(config, checkpointCacheSizeKB, false))
	if err != nil {
		_ = write.Close()
		_ = read.Close()
		_ = checkpointConn.Close()
		return nil, fmt.Errorf("store %s: open backup handle: %w", config.Name, err)
	}
	backupConn.SetMaxOpenConns(1)
	backupConn.SetMaxIdleConns(1)
	backupConn.SetConnMaxLifetime(0)

	store := &Store{
		config:           config,
		clock:            c,
		write:            write,
		read:             read,
		logger:           config.Logger.With(slog.String("database", config.Name)),
		fs:               config.FS,
		checkpointConn:   checkpointConn,
		backupConn:       backupConn,
		checkpointWanted: make(chan struct{}, 1),
		checkpointerDone: make(chan struct{}),
		queue:            newWriteQueue(),
		writerDone:       make(chan struct{}),
	}

	// The write handle goes first (it creates the file and page_size must be set before any write); closeHandles, never Close, because Close waits on a writer goroutine that has not started and would hang.
	if err := write.PingContext(ctx); err != nil {
		_ = store.closeHandles()
		return nil, fmt.Errorf("store %s: %w", config.Name, err)
	}
	if err := read.PingContext(ctx); err != nil {
		_ = store.closeHandles()
		return nil, fmt.Errorf("store %s: %w", config.Name, err)
	}
	if err := store.verifyPragmas(ctx); err != nil {
		_ = store.closeHandles()
		return nil, err
	}
	if err := restrictSidecars(ctx, store); err != nil {
		_ = store.closeHandles()
		return nil, err
	}

	go store.writeLoop()
	go store.checkpointLoop()
	return store, nil
}

// Name reports which database this is.
func (s *Store) Name() string { return s.config.Name }

// Now is the store's clock, for a derived value that depends on the time it is written at.
func (s *Store) Now() time.Time { return s.clock.Now() }

// Read exposes the read pool.
func (s *Store) Read() *sql.DB { return s.read }

// WriteDB exposes the single write connection (ADR-3).
func (s *Store) WriteDB() *sql.DB { return s.write }

// Close stops accepting writes, drains the queue, and closes both handles (Invariant 2, §15.2).
func (s *Store) Close() error {
	s.queue.close()
	<-s.writerDone

	// After the writer, so nothing asks for a checkpoint once the channel is shut.
	close(s.checkpointWanted)
	<-s.checkpointerDone

	var errs []error
	// The read pool closes before the checkpoint.
	if s.read != nil {
		if err := s.read.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close read pool: %w", err))
		}
	}
	if s.checkpointConn != nil {
		if err := s.checkpointConn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close checkpoint handle: %w", err))
		}
	}
	if s.backupConn != nil {
		if err := s.backupConn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close backup handle: %w", err))
		}
	}
	s.shutdownMaintenance()
	if s.write != nil {
		if err := s.write.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close write handle: %w", err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("store %s: %w", s.config.Name, errors.Join(errs...))
	}
	return nil
}

// shutdownMaintenance truncates the WAL and updates the query planner's statistics on a
// clean shutdown (section 15.2 step 6).
func (s *Store) shutdownMaintenance() {
	if _, err := s.write.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		s.logger.Warn("shutdown maintenance",
			slog.String("statement", "PRAGMA wal_checkpoint(TRUNCATE)"), slog.Any("error", err))
	}
	if err := optimizeAll(context.Background(), s.write); err != nil {
		s.logger.Warn("shutdown maintenance", slog.String("statement", "optimize"), slog.Any("error", err))
	}
}

func (s *Store) closeHandles() error {
	var errs []error
	if s.backupConn != nil {
		if err := s.backupConn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close backup handle: %w", err))
		}
	}
	if s.checkpointConn != nil {
		if err := s.checkpointConn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close checkpoint handle: %w", err))
		}
	}
	if s.read != nil {
		if err := s.read.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close read pool: %w", err))
		}
	}
	if s.write != nil {
		if err := s.write.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close write handle: %w", err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("store %s: %w", s.config.Name, errors.Join(errs...))
	}
	return nil
}

// createRestricted makes an empty database file at 0600 so the driver opens one
// that already exists. See documentation/setup/container-runtime.md.
func createRestricted(config Config) error {
	if _, err := config.FS.Stat(config.Path); err == nil {
		// Found, not created: ADR-14 does not enforce a mode on an existing file.
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("store %s: check %s: %w", config.Name, config.Path, err)
	}

	return createSecretFile(config, config.Path)
}

// restrictSidecars narrows the log and its index: the ncruces driver creates them world-readable.
func restrictSidecars(ctx context.Context, store *Store) error {
	// A read makes both exist, so neither appears after this with the wider mode.
	var version int
	if err := store.write.QueryRowContext(ctx, "PRAGMA schema_version").Scan(&version); err != nil {
		return fmt.Errorf("store %s: read: %w", store.config.Name, err)
	}
	for _, path := range []string{store.config.Path + "-wal", store.config.Path + "-shm"} {
		if err := store.fs.Chmod(path, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("store %s: restrict %s: %w", store.config.Name, path, err)
		}
	}
	return nil
}

func createSecretFile(config Config, path string) error {
	file, err := config.FS.CreateSecret(path)
	if err != nil {
		return fmt.Errorf("store %s: create %s: %w", config.Name, path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("store %s: close %s: %w", config.Name, path, err)
	}
	return nil
}
