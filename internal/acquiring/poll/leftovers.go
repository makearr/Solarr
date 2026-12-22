package poll

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// nonMediaExtensions are the files beside media that §10.7 tidies, told by extension; images and subtitles by their kind.
var nonMediaExtensions = []string{
	".accurip", ".bat", ".cmd", ".cue", ".db", ".ds_store", ".exe", ".htm", ".html", ".lnk", ".log", ".m3u", ".m3u8",
	".md5", ".nfo", ".nzb", ".par2", ".ps1", ".scr", ".sfv", ".sh", ".srr", ".txt", ".url", ".vbs",
}

// copyIdentity tells the bytes of a library copy.
type copyIdentity struct {
	size  int64
	quick string
}

type leftover struct {
	path string
	size int64
}

// tidyLeftovers recycles what an import left of its download: the files the library holds a verified copy of, the
// non-media beside them and the folders that empties. It answers the note for what stays, empty when nothing does.
func (j *Job) tidyLeftovers(ctx context.Context, acquisition library.Acquisition) string {
	if acquisition.DownloadDir == "" || j.config.Recycle == nil {
		return ""
	}
	dir := path.Clean(acquisition.DownloadDir)
	reason, err := j.tidy(ctx, acquisition, dir)
	if err != nil {
		j.config.Logger.Warn("the files of an imported download could not be tidied",
			slog.Int64("acquisition_id", acquisition.ID), slog.Any("error", err))
		reason = err.Error()
	}
	if reason == "" {
		return ""
	}
	return fmt.Sprintf("its files are still in %s: %s", dir, reason)
}

// tidyTurnedAway recycles the whole folder of a download the import refused, under the same guards as tidyLeftovers.
func (j *Job) tidyTurnedAway(ctx context.Context, acquisition library.Acquisition) string {
	if acquisition.DownloadDir == "" || j.config.Recycle == nil {
		return ""
	}
	dir := path.Clean(acquisition.DownloadDir)
	reason, err := j.tidyRefused(ctx, acquisition, dir)
	if err != nil {
		j.config.Logger.Warn("the files of a refused download could not be tidied",
			slog.Int64("acquisition_id", acquisition.ID), slog.Any("error", err))
		reason = err.Error()
	}
	if reason == "" {
		return ""
	}
	return fmt.Sprintf("its files are still in %s: %s", dir, reason)
}

func (j *Job) tidyRefused(ctx context.Context, acquisition library.Acquisition, dir string) (string, error) {
	info, err := j.config.FS.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if problem, err := j.mayTidy(ctx, acquisition, dir, info); err != nil || problem != "" {
		return problem, err
	}
	sessions, err := j.config.Sessions.ListForAcquisition(ctx, acquisition.ID)
	if err != nil {
		return "", err
	}
	var categoryID *int64
	for _, session := range sessions {
		categoryID = cmp.Or(session.CategoryID, categoryID)
	}
	files, folders := []leftover{{path: dir, size: info.Size}}, []string(nil)
	if info.IsDir {
		if files, folders, err = j.listDownload(dir); err != nil {
			return "", err
		}
	}
	return "", j.recycleAll(ctx, categoryID, dir, files, folders)
}

func (j *Job) recycleAll(ctx context.Context, categoryID *int64, dir string, files []leftover, folders []string) error {
	for _, file := range files {
		if err := j.config.Recycle(ctx, categoryID, dir, file.path); err != nil {
			return err
		}
	}
	// Deepest first; a folder that still holds something refuses to go.
	for _, folder := range slices.Backward(folders) {
		_ = j.config.FS.Remove(folder)
	}
	return nil
}

// tidy answers why something of dir stays; nothing is touched unless every guard passes.
func (j *Job) tidy(ctx context.Context, acquisition library.Acquisition, dir string) (string, error) {
	info, err := j.config.FS.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if problem, err := j.mayTidy(ctx, acquisition, dir, info); err != nil || problem != "" {
		return problem, err
	}
	copies, categoryID, problem, err := j.libraryCopies(ctx, acquisition.ID)
	if err != nil || problem != "" {
		return problem, err
	}
	var files []leftover
	var folders []string
	if info.IsDir {
		if files, folders, err = j.listDownload(dir); err != nil {
			return "", err
		}
	} else {
		files = []leftover{{path: dir, size: info.Size}}
	}
	remove, largest, err := j.importedAmong(files, copies)
	if err != nil {
		return "", err
	}
	if len(remove) == 0 {
		return "none of them is a file the library holds", nil
	}
	if info.IsDir {
		for _, file := range files {
			if !slices.Contains(remove, file) && isNonMedia(strings.TrimPrefix(file.path, dir+"/"), file.size, largest) {
				remove = append(remove, file)
			}
		}
	}
	if err := j.recycleAll(ctx, categoryID, dir, remove, folders); err != nil {
		return "", err
	}
	if len(remove) < len(files) {
		return notImported(dir, files, remove), nil
	}
	return "", nil
}

// mayTidy says why dir is not this download's alone to delete from.
func (j *Job) mayTidy(
	ctx context.Context, acquisition library.Acquisition, dir string, info fsx.FileInfo,
) (string, error) {
	if problem := j.checkPath(ctx, dir); problem != "" {
		return problem, nil
	}
	folders, err := j.config.DownloadFolders(ctx)
	if err != nil {
		return "", err
	}
	isFolder := func(current string) bool {
		return slices.ContainsFunc(folders, func(folder string) bool { return path.Clean(folder) == current })
	}
	// The second condition ends the climb at the top, whatever the folders say by now.
	for current := dir; !isFolder(current) && current != path.Dir(current); current = path.Dir(current) {
		link, err := j.config.FS.Lstat(current)
		if err != nil {
			return "", err
		}
		if link.Mode&fs.ModeSymlink != 0 {
			return "a link leads to it", nil
		}
	}
	// A category folder holds other downloads: only a folder named after the release is this download's own.
	if info.IsDir && !namedAfter(path.Base(dir), acquisition.CandidateTitle) {
		return "the folder is not named after the release", nil
	}
	roots, err := j.config.LibraryRoots(ctx)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		if overlaps(root, dir) {
			return "a library folder overlaps it", nil
		}
	}
	active, err := j.config.Acquisitions.ListActive(ctx)
	if err != nil {
		return "", err
	}
	imported, err := j.config.Acquisitions.ListImported(ctx)
	if err != nil {
		return "", err
	}
	for _, other := range append(active, imported...) {
		if other.ID != acquisition.ID && other.DownloadDir != "" && overlaps(other.DownloadDir, dir) {
			return "another download uses it", nil
		}
	}
	return "", nil
}

func overlaps(one, other string) bool { return fsx.Within(one, other) || fsx.Within(other, one) }

// longName is the length from which a client may have cut a folder name short.
const longName = 40

// namedAfter says folder is the release's own, ignoring punctuation and the ".1" a client adds to a taken name.
func namedAfter(folder, release string) bool {
	plain := func(name string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, name)
	}
	name, title := plain(folder), plain(release)
	if title == "" {
		return false
	}
	if rest, found := strings.CutPrefix(name, title); found {
		return len(rest) <= 2 && strings.Trim(rest, "0123456789") == ""
	}
	return len(name) >= longName && strings.HasPrefix(title, name)
}

// libraryCopies reads the library's copy of every file the download's sessions placed; one missing or changed in size
// stops the tidying, as the source is then all there is.
func (j *Job) libraryCopies(
	ctx context.Context, acquisitionID int64,
) (copies map[copyIdentity]bool, categoryID *int64, problem string, err error) {
	sessions, err := j.config.Sessions.ListForAcquisition(ctx, acquisitionID)
	if err != nil {
		return nil, nil, "", err
	}
	roots, err := j.config.LibraryRoots(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	copies = map[copyIdentity]bool{}
	const missing = "a library copy could not be verified"
	for _, session := range sessions {
		if session.CategoryID != nil {
			categoryID = session.CategoryID
		}
		placed, err := j.config.Sessions.UnitFiles(ctx, session.ID)
		if err != nil {
			return nil, nil, "", err
		}
		for _, files := range placed {
			for _, file := range files {
				size, quick, err := j.config.Physical.ObjectBytes(ctx, file.MediaObjectID)
				if err != nil {
					return nil, nil, "", err
				}
				paths, err := j.config.Physical.PathsForObject(ctx, file.MediaObjectID)
				if err != nil {
					return nil, nil, "", err
				}
				held := false
				for _, candidate := range paths {
					info, err := j.config.FS.Stat(path.Join(roots[candidate.RootFolderID], candidate.RelPath))
					held = held || (roots[candidate.RootFolderID] != "" && err == nil && info.Size == size)
				}
				if !held {
					return nil, nil, missing, nil
				}
				copies[copyIdentity{size, quick}] = true
			}
		}
		extras, err := j.config.Sessions.UnitExtras(ctx, session.ID)
		if err != nil {
			return nil, nil, "", err
		}
		for _, files := range extras {
			for _, extra := range files {
				full := path.Join(roots[extra.RootFolderID], extra.RelPath)
				info, err := j.config.FS.Stat(full)
				if roots[extra.RootFolderID] == "" || err != nil {
					return nil, nil, missing, nil //nolint:nilerr // told on the download instead
				}
				quick, err := library.QuickHash(j.config.FS, full, info.Size)
				if err != nil {
					return nil, nil, "", err
				}
				copies[copyIdentity{info.Size, quick}] = true
			}
		}
	}
	return copies, categoryID, "", nil
}

// listDownload lists the files under dir and its folders, parents before children; a link is a file never followed.
func (j *Job) listDownload(dir string) (files []leftover, folders []string, err error) {
	folders = []string{dir}
	for next := 0; next < len(folders); next++ {
		entries, err := j.config.FS.ReadDir(folders[next])
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range entries {
			full := path.Join(folders[next], entry.Name)
			info, err := j.config.FS.Lstat(full)
			if err != nil {
				return nil, nil, err
			}
			switch {
			case info.Mode&fs.ModeSymlink != 0:
				files = append(files, leftover{path: full, size: -1})
			case info.IsDir:
				folders = append(folders, full)
			default:
				files = append(files, leftover{path: full, size: info.Size})
			}
		}
	}
	return files, folders, nil
}

// importedAmong picks the files whose bytes a library copy holds, and the size of the largest of them.
func (j *Job) importedAmong(files []leftover, copies map[copyIdentity]bool) ([]leftover, int64, error) {
	var found []leftover
	largest := int64(0)
	for _, file := range files {
		for identity := range copies {
			if identity.size != file.size {
				continue
			}
			quick, err := library.QuickHash(j.config.FS, file.path, file.size)
			if err != nil {
				return nil, 0, err
			}
			if copies[copyIdentity{file.size, quick}] {
				found, largest = append(found, file), max(largest, file.size)
			}
			break
		}
	}
	return found, largest, nil
}

// namedLeftovers is how many of the files that stay a note names.
const namedLeftovers = 3

// notImported names the files that keep the folder.
func notImported(dir string, files, removed []leftover) string {
	var names []string
	for _, file := range files {
		if !slices.Contains(removed, file) {
			names = append(names, strings.TrimPrefix(file.path, dir+"/"))
		}
	}
	more := ""
	if len(names) > namedLeftovers {
		more = fmt.Sprintf(" and %d more", len(names)-namedLeftovers)
		names = names[:namedLeftovers]
	}
	return "not imported: " + strings.Join(names, ", ") + more
}

// isNonMedia says relPath is known not to be media; an unknown file is kept, and a video goes only as a sample smaller
// than what was imported.
func isNonMedia(relPath string, size, largestImported int64) bool {
	if size < 0 {
		return false
	}
	lower := strings.ToLower(relPath)
	switch filekind.Of(lower) {
	case filekind.Video:
		return filekind.IsSample(lower) && size < largestImported
	case filekind.Audio, filekind.Book:
		return false
	case filekind.Image, filekind.Subtitle:
		return true
	}
	return slices.Contains(nonMediaExtensions, path.Ext(lower))
}
