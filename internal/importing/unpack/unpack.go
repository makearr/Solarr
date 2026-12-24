// Package unpack opens the archives of an import source into a workspace, so that an archive is inspected, grouped
// and committed exactly like a folder (ADR-49). The workspace is outside every library root; nothing is ever
// extracted next to the archive, which may sit on a read-only download mount.
package unpack

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/archive"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// sizeFloor is the junk floor for classifying files here; archives are never below it.
const sizeFloor = 0

// Find lists the archives to open under root, one per set: the primary volume of a multipart set, or the single
// archive file. Paths are relative to root, in order.
func Find(ctx context.Context, fsys fsx.FS, root string) ([]string, error) {
	files, err := inspect.ListFiles(ctx, fsys, root, sizeFloor)
	if err != nil {
		return nil, err
	}
	return primaries(files), nil
}

// archivesOf is Find for an import source, which may be one loose archive: root is what the paths are relative to.
func archivesOf(ctx context.Context, fsys fsx.FS, source string) (root string, archives []string, err error) {
	info, err := fsys.Stat(source)
	if err != nil || info.IsDir {
		archives, err = Find(ctx, fsys, source)
		return source, archives, err
	}
	entries, err := fsys.ReadDir(path.Dir(source))
	if err != nil {
		return "", nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir {
			names = append(names, entry.Name)
		}
	}
	if OpensAlone(path.Base(source), names) {
		archives = []string{path.Base(source)}
	}
	return path.Dir(source), archives, nil
}

// OpensAlone says a file of a folder is an archive to open: a single one, or the first volume of a set among names.
func OpensAlone(name string, names []string) bool {
	files := make([]inspect.File, len(names))
	for index, other := range names {
		files[index] = inspect.File{RelPath: other, Class: inspect.ClassOfName(other)}
	}
	return slices.Contains(primaries(files), name)
}

// isComicBook says the file is a comic archive: a book's media, not a package to open.
func isComicBook(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".cbz", ".cbr", ".cb7", ".cbt":
		return true
	}
	return false
}

func primaries(files []inspect.File) []string {
	byDirectory := map[string][]string{}
	for _, file := range files {
		if file.Class == inspect.ClassArchive && !isComicBook(file.RelPath) {
			byDirectory[path.Dir(file.RelPath)] = append(byDirectory[path.Dir(file.RelPath)], path.Base(file.RelPath))
		}
	}
	var found []string
	for directory, names := range byDirectory {
		sets := archive.DetectMultipart(names)
		inSet := map[string]bool{}
		for _, set := range sets {
			found = append(found, path.Join(directory, set.Primary))
			for _, name := range names {
				if set.Has(name) {
					inSet[name] = true
				}
			}
		}
		for _, name := range names {
			if _, readable := archive.DetectFormat(name); readable && !inSet[name] {
				found = append(found, path.Join(directory, name))
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// Expand opens every archive under source into its own folder of workspace, named like the archive without its
// extension, and then every archive found inside those, up to limits.MaxDepth levels. It answers how many archives
// were opened; an archive that cannot be read fails the whole expansion, so nothing half-opened is imported.
func Expand(ctx context.Context, fsys fsx.FS, source, workspace string, limits archive.Limits) (int, error) {
	source, archives, err := archivesOf(ctx, fsys, source)
	if err != nil || len(archives) == 0 {
		return 0, err
	}
	opened := 0
	for _, relative := range archives {
		destination := path.Join(workspace, folderName(relative))
		count, err := open(ctx, fsys, path.Join(source, relative), destination, limits, 1)
		opened += count
		if err != nil {
			return opened, fmt.Errorf("unpack: %s: %w", relative, err)
		}
	}
	return opened, nil
}

// open extracts one archive into destination and recurses into the archives it held, in place: the workspace is
// ours, so a nested archive is replaced by the folder it opens to.
func open(ctx context.Context, fsys fsx.FS, source, destination string, limits archive.Limits, depth int) (int, error) {
	if err := fsys.MkdirAll(destination, 0o755); err != nil {
		return 0, err
	}
	if err := archive.Extract(ctx, fsys, source, destination, limits); err != nil {
		return 0, err
	}
	opened := 1
	if depth >= limits.MaxDepth {
		return opened, nil
	}
	nested, err := Find(ctx, fsys, destination)
	if err != nil {
		return opened, err
	}
	for _, relative := range nested {
		inner := path.Join(destination, relative)
		count, err := open(ctx, fsys, inner, strings.TrimSuffix(inner, path.Ext(inner)), limits, depth+1)
		opened += count
		if err != nil {
			return opened, fmt.Errorf("%s: %w", relative, err)
		}
		if err := removeVolumes(fsys, inner); err != nil {
			return opened, err
		}
	}
	return opened, nil
}

// removeVolumes deletes a nested archive's file and its other volumes once it has been opened.
func removeVolumes(fsys fsx.FS, primary string) error {
	directory := path.Dir(primary)
	entries, err := fsys.ReadDir(directory)
	if err != nil {
		return err
	}
	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index] = entry.Name
	}
	remove := volumesOf(names, path.Base(primary))
	for _, name := range remove {
		if err := fsys.Remove(path.Join(directory, name)); err != nil && !isMissing(err) {
			return err
		}
	}
	return nil
}

// volumesOf lists the files of the archive whose primary volume is primary: itself plus the rest of its set.
func volumesOf(names []string, primary string) []string {
	volumes := []string{primary}
	for _, set := range archive.DetectMultipart(names) {
		if set.Primary != primary {
			continue
		}
		for _, name := range names {
			if set.Has(name) && name != primary {
				volumes = append(volumes, name)
			}
		}
	}
	return volumes
}

func isMissing(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// folderName is where an archive's contents go: its relative path without the archive extension, so two archives
// in different folders never share one.
func folderName(relative string) string {
	name := relative
	for _, suffix := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".tbz2", ".txz"} {
		if strings.HasSuffix(strings.ToLower(name), suffix) {
			return strings.TrimSuffix(name, name[len(name)-len(suffix):])
		}
	}
	name = strings.TrimSuffix(name, path.Ext(name))
	// "Album.part01" from "Album.part01.rar": the volume marker is not part of the folder's name.
	lower := strings.ToLower(name)
	if marker := strings.LastIndex(lower, ".part"); marker >= 0 {
		volume := name[marker+len(".part"):]
		if volume != "" {
			for _, digit := range volume {
				if digit < '0' || digit > '9' {
					return name
				}
			}
			return name[:marker]
		}
	}
	return name
}

// SweepOlderThan removes the workspaces of dir last touched before cutoff and answers how many; a missing dir is none.
func SweepOlderThan(fsys fsx.FS, dir string, cutoff time.Time) (int, error) {
	rootInfo, err := fsys.Lstat(dir)
	if err != nil {
		if isMissing(err) {
			return 0, nil
		}
		return 0, err
	}
	if !rootInfo.IsDir || rootInfo.Mode&fs.ModeSymlink != 0 {
		return 0, fmt.Errorf("unpack: workspace root %q is not a directory", dir)
	}
	entries, err := fsys.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		folder := path.Join(dir, entry.Name)
		info, err := fsys.Lstat(folder)
		if err != nil {
			if isMissing(err) {
				continue
			}
			return removed, err
		}
		if !info.ModTime.Before(cutoff) {
			continue
		}
		if _, err := fsx.RemoveTree(fsys, folder); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// ArchiveFiles lists every file of every archive set under source (all volumes of each), by absolute path.
func ArchiveFiles(ctx context.Context, fsys fsx.FS, source string) ([]string, error) {
	source, archives, err := archivesOf(ctx, fsys, source)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, relative := range archives {
		directory := path.Dir(path.Join(source, relative))
		entries, err := fsys.ReadDir(directory)
		if err != nil {
			return files, err
		}
		names := make([]string, len(entries))
		for index, entry := range entries {
			names[index] = entry.Name
		}
		for _, name := range volumesOf(names, path.Base(relative)) {
			files = append(files, path.Join(directory, name))
		}
	}
	return files, nil
}
