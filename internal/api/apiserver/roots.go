package apiserver

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/makearr/Solarr/internal/platform/disktopo"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/privilege"
)

// ErrReadOnlyFilesystem is a root whose filesystem is mounted read only: no policy to set, the mount decides.
var ErrReadOnlyFilesystem = errors.New("apiserver: the filesystem is read only")

// windowsPath is a drive letter or a share name.
var windowsPath = regexp.MustCompile(`^([A-Za-z]:([\\/]|$)|\\\\)`)

// FilesystemRoots checks a candidate library root against a real filesystem.
// See documentation/setup/container-runtime.md.
type FilesystemRoots struct {
	FS fsx.FS
}

// Validate refuses a path that cannot be a library root at all.
func (r FilesystemRoots) Validate(path string) error {
	if path == "" {
		return errors.New("a path is required")
	}
	if windowsPath.MatchString(path) {
		return fmt.Errorf("%q is a Windows path, but Solarr runs on Linux here: mount that folder or share into the "+
			"container and give the path it has inside, such as /media/music", path)
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%q is not an absolute path", path)
	}

	info, err := r.FS.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%q does not exist inside the container; "+
				"check the volume is mounted at that path", path)
		}
		return fmt.Errorf("%q cannot be read: %w", path, err)
	}
	if !info.IsDir {
		return fmt.Errorf("%q is a file, not a folder", path)
	}
	return nil
}

// Writable reports whether this process can write here, naming the owner if
// not. A library root is never chowned.
func (r FilesystemRoots) Writable(path string) error {
	if err := r.probeWritable(path); err != nil {
		if errors.Is(err, syscall.EROFS) {
			return fmt.Errorf("%q is on a read-only filesystem: %w", path, ErrReadOnlyFilesystem)
		}
		info, statErr := r.FS.Stat(path)
		if statErr != nil {
			return err
		}
		return fmt.Errorf("%q is owned by uid=%d gid=%d with mode %04o; %s. "+
			"Either chown it to match, or set PUID and PGID to whoever owns it",
			path, info.UID, info.GID, info.Mode.Perm(), privilege.IdentityHint())
	}
	return nil
}

func (r FilesystemRoots) probeWritable(directory string) error {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Errorf("create write probe name: %w", err)
	}
	probe := filepath.Join(directory, ".mnx-write-probe-"+hex.EncodeToString(suffix))

	file, err := r.FS.Create(probe)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return errors.Join(err, r.FS.Remove(probe))
	}
	// Or every root the user adds gets a stray file.
	return r.FS.Remove(probe)
}

// Readable lists a download folder read-only; Solarr never writes there, someone else's client does (section 5.1).
func (r FilesystemRoots) Readable(path string) error {
	_, err := r.FS.ReadDir(path)
	return err
}

// Temporary is whether path is lost when the container is made again.
func (r FilesystemRoots) Temporary(path string) bool { return disktopo.InContainerLayer(r.FS, path) }

// Usage reports the filesystem's total and free bytes, the same numbers the capacity sweep records.
func (r FilesystemRoots) Usage(path string) (totalBytes, freeBytes int64, err error) {
	return r.FS.DiskUsage(path)
}
