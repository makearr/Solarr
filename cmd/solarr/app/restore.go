package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

// restoredFrom is what a database restored from the web interface is said to come from.
const restoredFrom = "uploaded backup"

// applyRestore swaps in a restore that was scheduled, before anything opens a database. A staged file that is not what
// was checked cancels it; a swap that fails half way refuses the start, and the next one finishes it.
func applyRestore(fsys fsx.FS, loaded config.Config, configPath string, wall clock.Clock, logger *slog.Logger) ([]store.RecoveryReport, config.Config, error) {
	directory := filepath.Join(loaded.Paths.DBDir, store.RestoreDirName)
	pending, err := store.Pending(fsys, directory)
	if err != nil || pending == nil {
		return nil, loaded, err
	}
	if err := store.Swap(fsys, loaded.Paths.DBDir, directory, *pending); err != nil {
		if errors.Is(err, store.ErrRestoreHalfDone) {
			return nil, loaded, fmt.Errorf("restore: %w; to start on the databases as they were, move the files in %s back into %s and delete %s",
				err, pending.Kept, loaded.Paths.DBDir, filepath.Join(directory, "pending.json"))
		}
		if !errors.Is(err, store.ErrInvalidBundle) {
			return nil, loaded, fmt.Errorf("restore: %w (start again to finish it, the replaced files are in %s)", err, pending.Kept)
		}
		logger.Error("the scheduled restore was dropped, nothing was replaced", slog.Any("error", err))
		return nil, loaded, errors.Join(store.CancelRestore(fsys, directory), discardUpload(fsys, directory))
	}
	if pending.EncryptionKey != "" {
		if loaded, err = writeEncryptionKey(fsys, configPath, pending.EncryptionKey); err != nil {
			return nil, loaded, fmt.Errorf("restore: the backup's encryption key was not written to config.yml: %w", err)
		}
	}
	if err := errors.Join(store.CancelRestore(fsys, directory), discardUpload(fsys, directory)); err != nil {
		return nil, loaded, err
	}
	reports := make([]store.RecoveryReport, len(pending.Databases))
	for i, database := range pending.Databases {
		reports[i] = store.RecoveryReport{
			Database: database.Name, Recovered: true, From: restoredFrom, BackupAt: pending.TakenAt,
			ReplacedPath: filepath.Join(pending.Kept, database.Name+".db"),
		}
	}
	// Only the notice is lost when this fails.
	if err := store.RecordRestore(fsys, directory, store.LastRestore{At: wall.Now(), TakenAt: pending.TakenAt, Kept: pending.Kept}); err != nil {
		logger.Warn("the restore was not noted for the web interface", slog.Any("error", err))
	}
	logger.Warn("databases restored from an uploaded backup", slog.String("replaced_files_kept_in", pending.Kept),
		slog.Time("backup_taken_at", pending.TakenAt), slog.Time("at", wall.Now()))
	return reports, loaded, nil
}

func writeEncryptionKey(fsys fsx.FS, configPath, key string) (config.Config, error) {
	file, err := fsys.Open(configPath)
	if err != nil {
		return config.Config{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	_ = file.Close()
	if err != nil {
		return config.Config{}, err
	}
	patched, err := config.SetEncryptionKey(data, key)
	if err != nil {
		return config.Config{}, err
	}
	err = fsx.WriteAtomicSecret(fsys, configPath, func(w io.Writer) error {
		_, err := w.Write(patched)
		return err
	})
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(fsys, configPath)
}

// uploadDirName holds the chunks of an upload, each named by the offset it starts at.
const uploadDirName = "upload"

func uploadParts(fsys fsx.FS, directory string) (paths []string, size int64, err error) {
	parts := filepath.Join(directory, uploadDirName)
	entries, err := fsys.ReadDir(parts)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name, "part-") {
			continue
		}
		info, err := fsys.Stat(filepath.Join(parts, entry.Name))
		if err != nil {
			return nil, 0, err
		}
		paths, size = append(paths, filepath.Join(parts, entry.Name)), size+info.Size
	}
	slices.Sort(paths)
	return paths, size, nil
}

func discardUpload(fsys fsx.FS, directory string) error {
	parts := filepath.Join(directory, uploadDirName)
	entries, err := fsys.ReadDir(parts)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := fsys.Remove(filepath.Join(parts, entry.Name)); err != nil {
			return err
		}
	}
	return nil
}

// partsReader reads the chunks as one stream, holding one file open at a time.
type partsReader struct {
	fs      fsx.FS
	paths   []string
	current io.ReadCloser
}

func (r *partsReader) Read(p []byte) (int, error) {
	for {
		if r.current == nil {
			if len(r.paths) == 0 {
				return 0, io.EOF
			}
			file, err := r.fs.Open(r.paths[0])
			if err != nil {
				return 0, err
			}
			r.current, r.paths = file, r.paths[1:]
		}
		n, err := r.current.Read(p)
		if errors.Is(err, io.EOF) {
			_ = r.current.Close()
			r.current, err = nil, nil
			if n == 0 {
				continue
			}
		}
		return n, err
	}
}

func (r *partsReader) Close() {
	if r.current != nil {
		_ = r.current.Close()
	}
}

// restoreState is the upload and what its check found, one at a time.
type restoreState struct {
	mu      sync.Mutex
	checked *store.StagedBundle
}

// restorer implements apiserver.Restores.
type restorer struct{ p *process }

var _ apiserver.Restores = restorer{}

// databaseDirectory is where the databases live on disk, also while RAM copies are what is open.
func (r restorer) databaseDirectory() string {
	if r.p.memory != nil && r.p.memory.databaseRunning {
		return r.p.memory.diskDBDir
	}
	return r.p.config.Paths.DBDir
}

func (r restorer) directory() string {
	return filepath.Join(r.databaseDirectory(), store.RestoreDirName)
}

// Upload takes one chunk; offset 0 starts an upload over, any other must continue it.
func (r restorer) Upload(_ context.Context, offset int64, chunk []byte) (int64, error) {
	r.p.restore.mu.Lock()
	defer r.p.restore.mu.Unlock()
	fsys, directory := r.p.fsys, r.directory()
	if pending, err := store.Pending(fsys, directory); err != nil {
		return 0, err
	} else if pending != nil {
		return 0, apiserver.ErrRestorePending
	}
	if offset == 0 {
		if err := discardUpload(fsys, directory); err != nil {
			return 0, err
		}
	}
	_, size, err := uploadParts(fsys, directory)
	if err != nil {
		return 0, err
	}
	if offset != size {
		return size, apiserver.ErrUploadOffset
	}
	r.p.restore.checked = nil
	parts := filepath.Join(directory, uploadDirName)
	if err := fsys.MkdirAll(parts, 0o700); err != nil {
		return 0, err
	}
	err = fsx.WriteAtomicSecret(fsys, filepath.Join(parts, fmt.Sprintf("part-%020d", offset)), func(w io.Writer) error {
		_, err := w.Write(chunk)
		return err
	})
	return size + int64(len(chunk)), err
}

// knownSchemas are this build's migrations of each database a bundle restores.
func knownSchemas() (map[string]store.Owner, error) {
	known := map[string]store.Owner{}
	for name, load := range map[string]func() (store.Owner, error){
		"settings": migrations.Settings, "jobs": migrations.Jobs, "library": migrations.Library, "statistics": migrations.Statistics,
	} {
		owner, err := load()
		if err != nil {
			return nil, err
		}
		known[name] = owner
	}
	return known, nil
}

// Check unpacks the upload and says whether it can be restored. Nothing current is touched.
func (r restorer) Check(ctx context.Context) (apiserver.RestorePreview, error) {
	r.p.restore.mu.Lock()
	defer r.p.restore.mu.Unlock()
	fsys, directory := r.p.fsys, r.directory()
	if pending, err := store.Pending(fsys, directory); err != nil {
		return apiserver.RestorePreview{}, err
	} else if pending != nil {
		return apiserver.RestorePreview{}, apiserver.ErrRestorePending
	}
	paths, size, err := uploadParts(fsys, directory)
	if err != nil {
		return apiserver.RestorePreview{}, err
	}
	if size == 0 {
		return apiserver.RestorePreview{}, apiserver.ErrNoUpload
	}
	known, err := knownSchemas()
	if err != nil {
		return apiserver.RestorePreview{}, err
	}
	source := &partsReader{fs: fsys, paths: paths}
	defer source.Close()
	staged, err := store.Stage(ctx, fsys, source, directory, known)
	if errors.Is(err, store.ErrInvalidBundle) {
		staged.Problems, err = append(staged.Problems, err.Error()), nil
	}
	if err != nil {
		return apiserver.RestorePreview{}, err
	}
	r.p.restore.checked = &staged
	return r.preview(staged), nil
}

// keyOf reads the encryption key of a bundled config.yml, "" for none.
func keyOf(data []byte) string {
	for line := range strings.Lines(string(data)) {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), "encryption_key:"); found {
			return strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return ""
}

// keyVerdict says how the backup's stored secrets can be read here.
func (r restorer) keyVerdict(staged store.StagedBundle) apiserver.RestoreKey {
	current := r.p.config.Security.EncryptionKey
	fromEnvironment := r.p.env != nil && config.EnvSet("security.encryption_key", r.p.env)
	switch bundled := keyOf(staged.Config); {
	case bundled == current:
		return apiserver.RestoreKeySame
	case bundled != "" && !fromEnvironment:
		if _, err := config.DecodeKey(bundled); err == nil {
			return apiserver.RestoreKeyFromBackup
		}
		return apiserver.RestoreKeyDifferent
	case bundled == "" && staged.Manifest != nil && staged.Manifest.KeyFingerprint == store.KeyFingerprint(current):
		return apiserver.RestoreKeySame
	case bundled == "" && (staged.Manifest == nil || staged.Manifest.KeyFingerprint == ""):
		return apiserver.RestoreKeyUnknown
	}
	return apiserver.RestoreKeyDifferent
}

func (r restorer) preview(staged store.StagedBundle) apiserver.RestorePreview {
	preview := apiserver.RestorePreview{Problems: staged.Problems, Key: r.keyVerdict(staged)}
	if staged.Manifest != nil {
		preview.Version, preview.TakenAt = staged.Manifest.Version, staged.Manifest.TakenAt
	}
	for _, database := range staged.Databases {
		preview.Databases = append(preview.Databases, apiserver.RestoreDatabase{Name: database.Name, Schema: database.Schema})
	}
	return preview
}

// Schedule backs up what is there now and leaves the checked upload to be swapped in at the next start.
func (r restorer) Schedule(ctx context.Context, acceptUnreadable bool) error {
	r.p.restore.mu.Lock()
	defer r.p.restore.mu.Unlock()
	staged := r.p.restore.checked
	if staged == nil || len(staged.Problems) > 0 {
		return apiserver.ErrNotChecked
	}
	verdict := r.keyVerdict(*staged)
	if !acceptUnreadable && (verdict == apiserver.RestoreKeyDifferent || verdict == apiserver.RestoreKeyUnknown) {
		return apiserver.ErrSecretsUnreadable
	}
	_, err := bundleBackup{
		FS: r.p.fsys, Directory: r.p.config.Paths.BackupDir, ConfigPath: r.p.configPath, Clock: clock.NewSystem(), Version: r.p.build.Version,
		Stores: []*store.Store{r.p.library, r.p.jobs, r.p.settings, r.p.statistics}, Staging: &r.p.backupStaging,
	}.Take(ctx)
	if err != nil {
		return fmt.Errorf("restore: nothing was scheduled, the current databases could not be backed up first: %w", err)
	}
	at := clock.NewSystem().Now().UTC()
	pending := store.PendingRestore{Databases: staged.Databases, Kept: filepath.Join(r.databaseDirectory(), "replaced-"+at.Format("20060102T150405Z"))}
	if staged.Manifest != nil {
		pending.TakenAt = staged.Manifest.TakenAt
	}
	if verdict == apiserver.RestoreKeyFromBackup {
		pending.EncryptionKey = keyOf(staged.Config)
	}
	return store.ScheduleRestore(r.p.fsys, r.directory(), pending)
}

// Status says what is waiting.
func (r restorer) Status(context.Context) (apiserver.RestoreStatus, error) {
	r.p.restore.mu.Lock()
	defer r.p.restore.mu.Unlock()
	pending, err := store.Pending(r.p.fsys, r.directory())
	if err != nil {
		return apiserver.RestoreStatus{}, err
	}
	_, size, err := uploadParts(r.p.fsys, r.directory())
	if err != nil {
		return apiserver.RestoreStatus{}, err
	}
	status := apiserver.RestoreStatus{Pending: pending != nil, UploadedBytes: size}
	last, err := store.LastRestored(r.p.fsys, r.directory())
	if err != nil {
		return apiserver.RestoreStatus{}, err
	}
	if last != nil {
		_, gate := r.p.fsys.Stat(r.p.restoreGatePath())
		status.Last = &apiserver.RestoreDone{At: last.At, TakenAt: last.TakenAt, Kept: last.Kept, SearchHeld: gate == nil}
	}
	if r.p.restore.checked != nil {
		preview := r.preview(*r.p.restore.checked)
		status.Preview = &preview
	}
	return status, nil
}

// Cancel drops the upload and a scheduled restore.
func (r restorer) Cancel(context.Context) error {
	r.p.restore.mu.Lock()
	defer r.p.restore.mu.Unlock()
	r.p.restore.checked = nil
	return errors.Join(store.CancelRestore(r.p.fsys, r.directory()), discardUpload(r.p.fsys, r.directory()))
}

// WithoutKey is the newest bundle with the encryption key taken out of its config.yml.
func (r restorer) WithoutKey(context.Context) (apiserver.BackupDownload, error) {
	bundles, err := store.ListBundles(r.p.fsys, r.p.config.Paths.BackupDir)
	if err != nil {
		return apiserver.BackupDownload{}, err
	}
	if len(bundles) == 0 {
		return apiserver.BackupDownload{}, apiserver.ErrNoBackup
	}
	reader, writer := io.Pipe()
	go func() {
		writer.CloseWithError(store.RewriteBundle(r.p.fsys, bundles[0].Path, writer, withoutKey))
	}()
	name := strings.Replace(path.Base(bundles[0].Path), ".tar.zst", ".without-key.tar.zst", 1)
	return apiserver.BackupDownload{Name: name, SizeBytes: -1, Content: reader}, nil
}

// withoutKey empties the key. A config.yml it cannot be found in is left out whole rather than sent with it.
func withoutKey(_ string, data []byte) []byte {
	stripped, err := config.SetEncryptionKey(data, "")
	if err != nil || keyOf(stripped) != "" {
		return []byte("# config.yml was left out: its encryption key could not be removed\n")
	}
	return stripped
}
