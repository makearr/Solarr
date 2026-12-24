package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// stagingDirName holds the database copies while they are checked, before they are packed; verifyingDirName is where the
// cleanup unpacks a bundle to check it, apart, as it runs without the staging lock.
const (
	stagingDirName   = ".staging"
	verifyingDirName = ".verifying"
)

// bundleBackup takes one rotation backup: a copy of every database, each checked, packed with config.yml.
type bundleBackup struct {
	FS         fsx.FS
	Directory  string
	ConfigPath string
	Stores     []*store.Store
	Clock      clock.Clock
	// Version is the build the manifest names.
	Version string
	// Staging is held while the staging folder is in use: the schedule and "back up now" share the folder.
	Staging *sync.Mutex
}

// Take answers the bundle's path; any copy that fails its check fails the whole backup and leaves no bundle.
func (b bundleBackup) Take(ctx context.Context) (string, error) {
	b.Staging.Lock()
	defer b.Staging.Unlock()
	staging := filepath.Join(b.Directory, stagingDirName)
	if err := b.FS.MkdirAll(staging, 0o700); err != nil {
		return "", fmt.Errorf("backup: create %s: %w", staging, err)
	}
	defer b.clearStaging(staging)

	members := make([]store.BundleMember, 0, len(b.Stores)+1)
	for _, target := range b.Stores {
		copied, err := target.Backup(ctx, staging, store.BackupRotation)
		if err != nil {
			return "", fmt.Errorf("back up %s: %w", target.Name(), err)
		}
		if err := store.VerifyFile(ctx, b.FS, target.Name(), copied); err != nil {
			if errors.Is(err, store.ErrCorrupt) {
				err = errors.Join(err, b.FS.Rename(copied, copied+store.DamagedSuffix))
			}
			return "", fmt.Errorf("the backup of %s is not valid: %w", target.Name(), err)
		}
		members = append(members, store.BundleMember{Name: target.Name() + ".db", Path: copied})
	}
	manifest, err := b.manifest(ctx, members, staging)
	if err != nil {
		return "", fmt.Errorf("backup: describe the bundle: %w", err)
	}
	members = append(members, store.BundleMember{Name: store.ConfigMember, Path: b.ConfigPath}, manifest)
	return store.WriteBundle(b.FS, b.Directory, b.Clock.Now(), members)
}

// manifest writes the bundle's description into the staging folder.
func (b bundleBackup) manifest(ctx context.Context, members []store.BundleMember, staging string) (store.BundleMember, error) {
	// A config.yml hand-edited into nonsense since the start must not stop the backups: the key is then not named.
	key := ""
	if loaded, err := config.Load(b.FS, b.ConfigPath); err == nil {
		key = loaded.Security.EncryptionKey
	}
	manifest, err := store.NewManifest(ctx, b.FS, members, b.Version, key, b.Clock.Now())
	if err != nil {
		return store.BundleMember{}, err
	}
	path := filepath.Join(staging, store.ManifestMember)
	err = fsx.WriteAtomic(b.FS, path, func(w io.Writer) error { return json.NewEncoder(w).Encode(manifest) })
	return store.BundleMember{Name: store.ManifestMember, Path: path}, err
}

func (b bundleBackup) clearStaging(staging string) {
	entries, err := b.FS.ReadDir(staging)
	if err != nil {
		return
	}
	for _, entry := range entries {
		path := filepath.Join(staging, entry.Name)
		if strings.HasSuffix(entry.Name, store.DamagedSuffix) {
			// Damaged copies are kept beside the backups, for a person to look at.
			_ = b.FS.Rename(path, filepath.Join(b.Directory, entry.Name))
			continue
		}
		_ = b.FS.Remove(path)
	}
}
