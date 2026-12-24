package store

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/makearr/Solarr/internal/platform/fsx"
)

// ManifestMember names a bundle's description of itself.
const ManifestMember = "manifest.json"

// RestoreDirName holds, beside the databases, an uploaded bundle and what was unpacked from it: the swap is a rename.
const RestoreDirName = "restore"

const (
	stagedDirName  = "staged"
	pendingName    = "pending.json"
	restoreMaxFile = 1 << 36
)

// Restorable are the databases a bundle restores; metadata.db is a cache.
var Restorable = []string{"settings", "jobs", "library", "statistics"}

// Manifest describes a bundle so a restore can tell a whole one from a broken or a newer one.
type Manifest struct {
	Version        string             `json:"version"`
	TakenAt        time.Time          `json:"taken_at"`
	KeyFingerprint string             `json:"key_fingerprint,omitempty"`
	Databases      []ManifestDatabase `json:"databases"`
}

// ManifestDatabase is one database of a bundle.
type ManifestDatabase struct {
	Name   string `json:"name"`
	Schema int    `json:"schema"`
	SHA256 string `json:"sha256"`
}

// KeyFingerprint tells two encryption keys apart without saying either; "" for none.
func KeyFingerprint(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("solarr-key:" + key))
	return hex.EncodeToString(sum[:6])
}

// NewManifest reads the database copies about to be bundled.
func NewManifest(ctx context.Context, fsys fsx.FS, members []BundleMember, version, key string, at time.Time) (Manifest, error) {
	manifest := Manifest{Version: version, TakenAt: at.UTC(), KeyFingerprint: KeyFingerprint(key)}
	for _, member := range members {
		name, ok := strings.CutSuffix(member.Name, ".db")
		if !ok {
			continue
		}
		sum, err := fileSum(fsys, member.Path)
		if err != nil {
			return Manifest{}, err
		}
		schema, err := SchemaVersion(ctx, member.Path)
		if err != nil {
			return Manifest{}, err
		}
		manifest.Databases = append(manifest.Databases, ManifestDatabase{Name: name, Schema: schema, SHA256: sum})
	}
	return manifest, nil
}

// SchemaVersion is the newest core migration a database file records, 0 for none.
func SchemaVersion(ctx context.Context, path string) (int, error) {
	db, err := sql.Open(driverName, fileURI(path))
	if err != nil {
		return 0, fmt.Errorf("store: open %q: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	var version int
	err = db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migration WHERE owner = ?", CoreOwner).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: read the schema of %q: %w", path, err)
	}
	return version, nil
}

// checkMigrations refuses what the next start would: a newer schema, or a migration that is not the one this build carries.
func checkMigrations(ctx context.Context, path string, owner Owner) error {
	db, err := sql.Open(driverName, fileURI(path))
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	applied, err := readChecksums(ctx, db)
	if err != nil {
		return err
	}
	_, err = planMigrations(applied, []Owner{owner})
	return err
}

func fileSum(fsys fsx.FS, path string) (string, error) {
	file, err := fsys.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// RewriteBundle copies the bundle at path to w with each member passed through change; a member it drops is left out.
func RewriteBundle(fsys fsx.FS, path string, w io.Writer, change func(name string, content []byte) []byte) error {
	encoder, err := zstd.NewWriter(w)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(encoder)
	err = readBundle(fsys, path, func(name string, content io.Reader) (bool, error) {
		if name != ConfigMember {
			// Databases are streamed: their size is in the header the reader just gave.
			sized, ok := content.(*memberReader)
			if !ok {
				return false, fmt.Errorf("store: member %q has no size", name)
			}
			if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: sized.size}); err != nil {
				return false, err
			}
			_, err := io.Copy(archive, content)
			return false, err
		}
		data, err := io.ReadAll(io.LimitReader(content, 1<<20))
		if err != nil {
			return false, err
		}
		data = change(name, data)
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data))}); err != nil {
			return false, err
		}
		_, err = archive.Write(data)
		return false, err
	})
	// A walk to the end answers "not found": nothing was being looked for.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return encoder.Close()
}

// StagedBundle is what an uploaded bundle holds, unpacked beside the databases and checked.
type StagedBundle struct {
	Manifest  *Manifest
	Databases []ManifestDatabase
	// Config is the bundled config.yml.
	Config []byte
	// Problems are why it cannot be restored; none means it can.
	Problems []string
}

// Stage unpacks a bundle read from source into directory/staged and checks it against known, this build's migrations by
// database.
func Stage(ctx context.Context, fsys fsx.FS, source io.Reader, directory string, known map[string]Owner) (StagedBundle, error) {
	staged := filepath.Join(directory, stagedDirName)
	var found StagedBundle
	if err := discardStaged(fsys, directory); err != nil {
		return found, err
	}
	if err := fsys.MkdirAll(staged, 0o700); err != nil {
		return found, err
	}
	var names []string
	err := walkBundle(source, func(name string, content io.Reader) (bool, error) {
		database, isDatabase := strings.CutSuffix(name, ".db")
		switch {
		case isDatabase && slices.Contains(Restorable, database) && !slices.Contains(names, database):
			names = append(names, database)
			return false, fsx.WriteAtomicSecret(fsys, filepath.Join(staged, name), func(w io.Writer) error {
				_, err := io.Copy(w, io.LimitReader(content, restoreMaxFile))
				return err
			})
		case name == ConfigMember:
			var err error
			found.Config, err = io.ReadAll(io.LimitReader(content, 1<<20))
			return false, err
		case name == ManifestMember:
			var manifest Manifest
			if err := json.NewDecoder(io.LimitReader(content, 1<<20)).Decode(&manifest); err != nil {
				return false, fmt.Errorf("%w: its manifest cannot be read", ErrInvalidBundle)
			}
			found.Manifest = &manifest
			return false, nil
		}
		return false, fmt.Errorf("%w: it holds %q, which a Solarr backup does not", ErrInvalidBundle, name)
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return found, err
	}
	problem := func(format string, arguments ...any) {
		found.Problems = append(found.Problems, fmt.Sprintf(format, arguments...))
	}
	if len(found.Config) == 0 {
		problem("it holds no %s", ConfigMember)
	}
	for _, name := range Restorable {
		if !slices.Contains(names, name) {
			problem("it holds no %s.db", name)
			continue
		}
		path := filepath.Join(staged, name+".db")
		sum, err := fileSum(fsys, path)
		if err != nil {
			return found, err
		}
		if found.Manifest != nil && !slices.ContainsFunc(found.Manifest.Databases, func(listed ManifestDatabase) bool {
			return listed.Name == name && listed.SHA256 == sum
		}) {
			problem("%s.db is not the file the manifest describes", name)
			continue
		}
		if err := VerifyFile(ctx, fsys, name, path); err != nil {
			problem("%s.db fails its check: %v", name, err)
			continue
		}
		schema, err := SchemaVersion(ctx, path)
		if err != nil {
			problem("%s.db is not a Solarr database: %v", name, err)
			continue
		}
		if schema == 0 {
			problem("%s.db records no schema", name)
		} else if err := checkMigrations(ctx, path, known[name]); err != nil {
			problem("%s.db cannot be opened by this build: %v", name, err)
		}
		found.Databases = append(found.Databases, ManifestDatabase{Name: name, Schema: schema, SHA256: sum})
	}
	return found, nil
}

// PendingRestore is a staged bundle waiting for the next start.
type PendingRestore struct {
	Databases []ManifestDatabase `json:"databases"`
	// Kept is where the replaced files go, chosen once so a swap cut short resumes into the same place.
	Kept string `json:"kept"`
	// TakenAt is when the backup was made, zero when it does not say.
	TakenAt time.Time `json:"taken_at"`
	// EncryptionKey is the bundle's key, to be put into config.yml; "" keeps the current one.
	EncryptionKey string `json:"encryption_key,omitempty"`
}

// ScheduleRestore leaves the staged databases to be swapped in at the next start.
func ScheduleRestore(fsys fsx.FS, directory string, pending PendingRestore) error {
	encoded, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	return fsx.WriteAtomicSecret(fsys, filepath.Join(directory, pendingName), func(w io.Writer) error {
		_, err := w.Write(encoded)
		return err
	})
}

// Pending answers the restore waiting in directory, nil for none.
func Pending(fsys fsx.FS, directory string) (*PendingRestore, error) {
	file, err := fsys.Open(filepath.Join(directory, pendingName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var pending PendingRestore
	if err := json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&pending); err != nil {
		return nil, fmt.Errorf("store: read the pending restore: %w", err)
	}
	return &pending, nil
}

const lastName = "last.json"

// LastRestore is the newest restore that went through, for the web interface to say so.
type LastRestore struct {
	At      time.Time `json:"at"`
	TakenAt time.Time `json:"taken_at"`
	Kept    string    `json:"kept"`
}

// RecordRestore leaves what LastRestored answers.
func RecordRestore(fsys fsx.FS, directory string, last LastRestore) error {
	encoded, err := json.Marshal(last)
	if err != nil {
		return err
	}
	return fsx.WriteAtomicSecret(fsys, filepath.Join(directory, lastName), func(w io.Writer) error {
		_, err := w.Write(encoded)
		return err
	})
}

// LastRestored answers the newest restore, nil for none.
func LastRestored(fsys fsx.FS, directory string) (*LastRestore, error) {
	file, err := fsys.Open(filepath.Join(directory, lastName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var last LastRestore
	if err := json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&last); err != nil {
		return nil, fmt.Errorf("store: read the last restore: %w", err)
	}
	return &last, nil
}

// CancelRestore forgets a waiting restore and what was unpacked for it.
func CancelRestore(fsys fsx.FS, directory string) error {
	if err := fsys.Remove(filepath.Join(directory, pendingName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return discardStaged(fsys, directory)
}

// discardStaged removes the unpacked copies; they came out of a bundle that is still where it was.
func discardStaged(fsys fsx.FS, directory string) error {
	staged := filepath.Join(directory, stagedDirName)
	entries, err := fsys.ReadDir(staged)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := fsys.Remove(filepath.Join(staged, entry.Name)); err != nil {
			return err
		}
	}
	return nil
}

// ErrRestoreHalfDone says a swap was cut short and cannot be finished: some databases are already the restored ones.
var ErrRestoreHalfDone = errors.New("store: the restore is half done")

// Swap moves the current database files into pending.Kept and the staged ones into their place; run again after being cut
// short it does the rest. Nothing is deleted. The staged files are checked first, so a damaged one moves nothing more.
func Swap(fsys fsx.FS, dbDirectory, directory string, pending PendingRestore) error {
	staged := filepath.Join(directory, stagedDirName)
	exists := func(path string) (bool, error) {
		_, err := fsys.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	var waiting []ManifestDatabase
	var damaged error
	moved := false
	for _, database := range pending.Databases {
		path, current := filepath.Join(staged, database.Name+".db"), filepath.Join(dbDirectory, database.Name+".db")
		for _, suffix := range []string{"-wal", "-shm", ""} {
			found, err := exists(filepath.Join(pending.Kept, database.Name+".db"+suffix))
			if err != nil {
				return err
			}
			moved = moved || found
		}
		found, err := exists(path)
		if err != nil {
			return err
		}
		if found {
			sum, err := fileSum(fsys, path)
			if err != nil {
				return err
			}
			if sum != database.SHA256 {
				damaged = fmt.Errorf("the staged %s.db changed since it was checked", database.Name)
				continue
			}
			waiting = append(waiting, database)
			continue
		}
		// Nothing opens a database until the swap is over, so one already swapped still has its checked sum.
		placed, err := exists(current)
		if err != nil {
			return err
		}
		sum := ""
		if placed {
			if sum, err = fileSum(fsys, current); err != nil {
				return err
			}
		}
		if sum != database.SHA256 {
			damaged = fmt.Errorf("the staged %s.db is gone", database.Name)
			continue
		}
		moved = true
	}
	if damaged != nil {
		if moved {
			return fmt.Errorf("%w: %w", ErrRestoreHalfDone, damaged)
		}
		return fmt.Errorf("%w: %w", ErrInvalidBundle, damaged)
	}
	if err := fsys.MkdirAll(pending.Kept, 0o700); err != nil {
		return err
	}
	for _, database := range waiting {
		current := filepath.Join(dbDirectory, database.Name+".db")
		// The log goes first: left beside another database it would be replayed into it.
		for _, suffix := range []string{"-wal", "-shm", ""} {
			found, err := exists(current + suffix)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			if err := fsys.Rename(current+suffix, filepath.Join(pending.Kept, database.Name+".db"+suffix)); err != nil {
				return fmt.Errorf("store: keep the replaced %s.db%s: %w", database.Name, suffix, err)
			}
		}
		if err := fsys.Rename(filepath.Join(staged, database.Name+".db"), current); err != nil {
			return fmt.Errorf("store: put the restored %s.db in place: %w", database.Name, err)
		}
	}
	return nil
}
