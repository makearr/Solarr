package fsx

import (
	"errors"
	"io/fs"
	"path/filepath"
)

// RemoveTree deletes root and everything below it, children first, and answers how many files it removed. A symlink is
// unlinked, never followed; what is already gone is not an error.
func RemoveTree(fsys FS, root string) (files int, err error) {
	info, err := fsys.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir {
		return 1, removeIfThere(fsys, root)
	}
	children, err := fsys.ReadDir(root)
	if err != nil {
		return 0, err
	}
	for _, child := range children {
		removed, err := RemoveTree(fsys, filepath.Join(root, child.Name))
		files += removed
		if err != nil {
			return files, err
		}
	}
	return files, removeIfThere(fsys, root)
}

func removeIfThere(fsys FS, path string) error {
	if err := fsys.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
