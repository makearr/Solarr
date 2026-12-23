package fsx

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
)

// tempPrefix marks a partial write. The name is distinctive so a crash leaves
// something obviously ours rather than something that looks like a media file.
const tempPrefix = ".mnx-tmp-"

// WriteAtomic writes through a temporary file in the destination's own directory and renames it
// into place, so an interrupted write leaves the library untouched (§15.2).
func WriteAtomic(fsys FS, destination string, write func(io.Writer) error) error {
	return writeAtomic(destination, fsys.Create, write, fsys.Rename, fsys.Remove)
}

// WriteAtomicSecret is WriteAtomic for a credential. The mode goes on the
// temporary, which is what actually holds the secret; the rename carries it.
func WriteAtomicSecret(fsys FS, destination string, write func(io.Writer) error) error {
	return writeAtomic(destination, fsys.CreateSecret, write, fsys.Rename, fsys.Remove)
}

// WriteAtomicSecretNew publishes a new secret file atomically and fails if destination exists: linked, not renamed,
// so two first writers cannot replace each other's result. It is synced first: the file may be the only copy of a key.
func WriteAtomicSecretNew(fsys FS, destination string, write func(io.Writer) error) error {
	publish := func(temporary, destination string) error {
		if err := fsys.Sync(temporary); err != nil {
			return err
		}
		if err := fsys.Link(temporary, destination); err != nil {
			return err
		}
		_ = fsys.Remove(temporary)
		return nil
	}
	return writeAtomic(destination, fsys.CreateSecret, write, publish, fsys.Remove)
}

func writeAtomic(
	destination string,
	create func(string) (io.WriteCloser, error),
	write func(io.Writer) error,
	publish func(temporary, destination string) error,
	remove func(string) error,
) error {
	suffix, err := randomSuffix()
	if err != nil {
		return err
	}
	// The name is cut so that a destination near the filesystem's limit still has a valid temporary.
	base := truncateBytes(filepath.Base(destination), maxComponentBytes-len(tempPrefix)-len(suffix)-1)
	temporary := filepath.Join(filepath.Dir(destination), tempPrefix+base+"."+suffix)

	file, err := create(temporary)
	if err != nil {
		return fmt.Errorf("create temporary for %q: %w", destination, err)
	}
	// The cleanup errors are deliberately dropped: the caller needs the reason the write failed,
	// and a failed removal of a temporary cannot corrupt the destination, which was never touched.
	if err := write(file); err != nil {
		_ = file.Close()
		_ = remove(temporary)
		return fmt.Errorf("write %q: %w", destination, err)
	}
	if err := file.Close(); err != nil {
		_ = remove(temporary)
		return fmt.Errorf("close temporary for %q: %w", destination, err)
	}
	if err := publish(temporary, destination); err != nil {
		_ = remove(temporary)
		return fmt.Errorf("publish %q: %w", destination, err)
	}
	return nil
}

// IsTemporary reports whether name is one of our partial writes. A scan skips
// them rather than trying to identify a half-written file.
func IsTemporary(name string) bool {
	return len(name) > len(tempPrefix) && name[:len(tempPrefix)] == tempPrefix
}

func randomSuffix() (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate temporary name: %w", err)
	}
	return hex.EncodeToString(raw), nil
}
