package fsx

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// World-readable on purpose: a media server reads imported files as another
// user. Do not tighten it to protect secrets -- see secretFilePerm.
const filePerm fs.FileMode = 0o644

// For files whose contents are a credential. ADR-14's "no chmod requirement"
// governs a file we find, not the mode we choose when creating one.
const secretFilePerm fs.FileMode = 0o600

// staleAttempts is how often a syscall is retried after ESTALE (§11.2).
const staleAttempts = 3

// OS is the production filesystem. It targets Linux, matching the deployment
// (§20.2) — Reflink in particular is a Linux ioctl.
type OS struct{}

// NewOS returns the production filesystem.
func NewOS() OS { return OS{} }

func (OS) Stat(path string) (FileInfo, error) {
	return retryStale(func() (FileInfo, error) {
		info, err := os.Stat(path)
		if err != nil {
			return FileInfo{}, err
		}
		return infoFrom(info), nil
	})
}

func (OS) Lstat(path string) (FileInfo, error) {
	return retryStale(func() (FileInfo, error) {
		info, err := os.Lstat(path)
		if err != nil {
			return FileInfo{}, err
		}
		return infoFrom(info), nil
	})
}

func (OS) Open(path string) (File, error) {
	return retryStale(func() (File, error) {
		return os.Open(path)
	})
}

func (OS) Create(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, filePerm)
}

// Append opens a file to add to its end.
func (OS) Append(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, filePerm)
}

// Created restricted, never chmod-ed after: that would leave a window open
// exactly while the file holds the key.
func (OS) CreateSecret(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, secretFilePerm)
}

func (OS) MkdirAll(path string, perm fs.FileMode) error { return os.MkdirAll(path, perm) }

// Chown is os.Chown, here so the forbidigo choke point stays absolute.
func (OS) Chown(path string, uid, gid int) error { return os.Chown(path, uid, gid) }

// Sync flushes the file at path to disk.
func (OS) Sync(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// Lchown is os.Lchown.
func (OS) Lchown(path string, uid, gid int) error { return os.Lchown(path, uid, gid) }

func (OS) Chmod(path string, mode fs.FileMode) error { return os.Chmod(path, mode) }

// Chtimes leaves the access time at the modification time; nothing reads it.
func (OS) Chtimes(path string, modTime time.Time) error { return os.Chtimes(path, modTime, modTime) }
func (OS) Rename(oldPath, newPath string) error         { return os.Rename(oldPath, newPath) }
func (OS) Remove(path string) error                     { return os.Remove(path) }
func (OS) Link(oldPath, newPath string) error           { return os.Link(oldPath, newPath) }
func (OS) Symlink(oldPath, newPath string) error        { return os.Symlink(oldPath, newPath) }

func (OS) ReadDir(path string) ([]DirEntry, error) {
	return retryStale(func() ([]DirEntry, error) {
		read, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		entries := make([]DirEntry, 0, len(read))
		for _, entry := range read {
			entries = append(entries, DirEntry{Name: entry.Name(), IsDir: entry.IsDir()})
		}
		return entries, nil
	})
}

// Resolve expands symlinks in the part of path that exists and keeps the rest
// verbatim, so a destination can be checked for containment before it is created.
func (OS) Resolve(path string) (string, error) { return resolveExisting(path, 0) }

// DiskUsage reports statfs(2) for the filesystem holding path; free is Bavail, not Bfree, since root's reserve is not this process's to use.
func (OS) DiskUsage(path string) (totalBytes, freeBytes int64, err error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, fmt.Errorf("fsx: disk usage %s: %w", path, err)
	}
	return blockBytes(stat.Blocks, stat.Bsize), blockBytes(stat.Bavail, stat.Bsize), nil
}

// blockBytes is blocks times the block size, saturating at MaxInt64 so a huge filesystem never wraps negative.
func blockBytes(blocks uint64, blockSize int64) int64 {
	if blockSize <= 0 {
		return 0
	}
	if blocks > uint64(math.MaxInt64)/uint64(blockSize) {
		return math.MaxInt64
	}
	return int64(blocks) * blockSize
}

// FilesystemID is stat(2)'s device number.
func (OS) FilesystemID(path string) (string, error) {
	var stat syscall.Stat_t
	if err := syscall.Stat(path, &stat); err != nil {
		return "", fmt.Errorf("fsx: filesystem of %s: %w", path, err)
	}
	return fmt.Sprintf("dev:%d", uint64(stat.Dev)), nil //nolint:unconvert // Dev's width differs by platform
}

// maxDanglingLinks bounds a chain of links whose targets do not exist, as the kernel bounds a chain that does.
const maxDanglingLinks = 40

func resolveExisting(path string, links int) (string, error) {
	cleaned := filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	// A link to something missing is followed too: a write through it would land at its target, outside the root.
	if target, err := os.Readlink(cleaned); err == nil {
		if links >= maxDanglingLinks {
			return "", syscall.ELOOP
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cleaned), target)
		}
		return resolveExisting(target, links+1)
	}

	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		return cleaned, nil // reached the filesystem root without finding it
	}
	resolvedParent, err := resolveExisting(parent, links)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(cleaned)), nil
}

func infoFrom(info fs.FileInfo) FileInfo {
	converted := FileInfo{
		Name:    info.Name(),
		Size:    info.Size(),
		Mode:    info.Mode(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
		UID:     -1,
		GID:     -1,
	}
	// Not part of fs.FileInfo, but section 14.3 promises to name the owner.
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		converted.UID = int(stat.Uid)
		converted.GID = int(stat.Gid)
		converted.Inode = stat.Ino
		converted.ChangeTime = time.Unix(stat.Ctim.Unix())
		converted.Nlink = uint64(stat.Nlink) //nolint:unconvert // 32 bits wide on arm64
	}
	return converted
}

func retryStale[T any](operation func() (T, error)) (T, error) {
	var result T
	var err error
	for attempt := 0; attempt < staleAttempts; attempt++ {
		result, err = operation()
		if err == nil || !errors.Is(err, syscall.ESTALE) {
			return result, err
		}
	}
	return result, err
}
