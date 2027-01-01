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

// Result is what Expand made of a source's archives; paths are relative to the source unless said otherwise.
type Result struct {
	// Opened counts the archives extracted, nested ones included.
	Opened int
	// Volumes are the files of every archive found, opened or not.
	Volumes []string
	// Complete are the volumes of the archives opened with everything inside them, by absolute path.
	Complete []string
	// Folders are the workspace folders the opened archives were extracted into, by absolute path.
	Folders []string
	Failed  []Failure
}

// Failure is an archive that could not be opened; one found inside another is named "outer.zip/inner.zip".
type Failure struct {
	Archive string
	Bytes   int64
	Err     error
}

// Expand opens every archive under source into its own folder of workspace, named like the archive without its
// extension, and then every archive found inside those, up to limits.MaxDepth levels. An archive that cannot be read
// is reported and leaves nothing behind; the others are opened all the same.
func Expand(ctx context.Context, fsys fsx.FS, source, workspace string, limits archive.Limits) (Result, error) {
	var result Result
	source, archives, err := archivesOf(ctx, fsys, source)
	if err != nil {
		return result, err
	}
	for _, relative := range archives {
		volumes, err := volumes(fsys, source, relative)
		if err != nil {
			return result, err
		}
		result.Volumes = append(result.Volumes, volumes...)
		destination := path.Join(workspace, folderName(relative))
		// "a.zip" and "a.rar" get a folder each, so a failure removes only its own.
		if _, err := fsys.Stat(destination); err == nil {
			destination += " (" + strings.TrimPrefix(path.Ext(relative), ".") + ")"
		}
		var nested []Failure
		count, err := open(ctx, fsys, path.Join(source, relative), destination, limits, 1, &nested)
		result.Opened += count
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err != nil {
			if _, removeErr := fsx.RemoveTree(fsys, destination); removeErr != nil && !isMissing(removeErr) {
				return result, removeErr
			}
			result.Failed = append(result.Failed, Failure{Archive: relative, Bytes: sizeOf(fsys, source, volumes), Err: err})
			continue
		}
		result.Folders = append(result.Folders, destination)
		for _, failure := range nested {
			failure.Archive = path.Join(relative, strings.TrimPrefix(failure.Archive, destination+"/"))
			result.Failed = append(result.Failed, failure)
		}
		if len(nested) == 0 {
			for _, volume := range volumes {
				result.Complete = append(result.Complete, path.Join(source, volume))
			}
		}
	}
	return result, nil
}

// volumes are the files of the set whose primary volume is relative, as paths beside it.
func volumes(fsys fsx.FS, source, relative string) ([]string, error) {
	entries, err := fsys.ReadDir(path.Dir(path.Join(source, relative)))
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index] = entry.Name
	}
	found := volumesOf(names, path.Base(relative))
	for index, name := range found {
		found[index] = path.Join(path.Dir(relative), name)
	}
	return found, nil
}

func sizeOf(fsys fsx.FS, source string, files []string) (bytes int64) {
	for _, file := range files {
		if info, err := fsys.Stat(path.Join(source, file)); err == nil {
			bytes += info.Size
		}
	}
	return bytes
}

// open extracts one archive into destination and recurses into the archives it held, in place: the workspace is
// ours, so a nested archive is replaced by the folder it opens to. One that cannot be read stays as it is, in failed.
func open(
	ctx context.Context, fsys fsx.FS, source, destination string, limits archive.Limits, depth int, failed *[]Failure,
) (int, error) {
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
		folder := strings.TrimSuffix(inner, path.Ext(inner))
		_, existed := fsys.Stat(folder)
		count, err := open(ctx, fsys, inner, folder, limits, depth+1, failed)
		opened += count
		if ctx.Err() != nil {
			return opened, ctx.Err()
		}
		if err != nil {
			if existed != nil {
				if _, removeErr := fsx.RemoveTree(fsys, folder); removeErr != nil && !isMissing(removeErr) {
					return opened, removeErr
				}
			}
			*failed = append(*failed, Failure{Archive: inner, Bytes: sizeOf(fsys, destination, []string{relative}), Err: err})
			continue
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
