package renamejob

import (
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// companionsOf turns the changed proposals into targets with their companions, the rules in documentation/reference/naming.md;
// known are the media files' paths on the root.
func companionsOf(fsys fsx.FS, rootPath string, known map[string]bool, proposals []proposal) []Target {
	listing := folderListing{fsys: fsys, root: rootPath, folders: map[string]folderEntries{}}
	claimed := map[string]bool{}
	taken := map[string]bool{}
	for _, p := range proposals {
		claimed[p.file.RelPath] = true
		taken[p.named.RelPath] = true
	}
	targets := make([]Target, 0, len(proposals))
	for _, p := range proposals {
		if !p.changed() {
			continue
		}
		target := Target{
			MediaObjectID: p.file.MediaObjectID, WorkID: p.file.WorkID, SizeBytes: p.file.SizeBytes,
			CurrentRelPath: p.file.RelPath, ProposedRelPath: p.named.RelPath, Warnings: p.named.Warnings,
		}
		dir, stem := path.Dir(p.file.RelPath), stemOf(p.file.RelPath)
		newDir, newStem := path.Dir(p.named.RelPath), stemOf(p.named.RelPath)
		siblings := listing.files(dir)
		for _, entry := range siblings {
			rel := path.Join(dir, entry.Name)
			ending, ok := strings.CutPrefix(entry.Name, stem)
			if !ok || claimed[rel] || known[rel] || isMedia(rel) || !startsEnding(ending) || longerOwner(entry.Name, stem, siblings) {
				continue
			}
			dest := path.Join(newDir, newStem+ending)
			if taken[dest] {
				continue
			}
			claimed[rel], taken[dest] = true, true
			target.Companions = append(target.Companions, mover.Companion{SourceRelPath: rel, DestRelPath: dest})
		}
		targets = append(targets, target)
	}

	first := firstTargets(targets)
	for _, level := range []int{0, 1} {
		movedTo := movedFolders(proposals, level, listing, known)
		for _, old := range slices.Sorted(maps.Keys(movedTo)) {
			index, found := first[old]
			if !found {
				continue
			}
			for _, entry := range listing.files(old) {
				rel := path.Join(old, entry.Name)
				dest := path.Join(movedTo[old], entry.Name)
				if claimed[rel] || known[rel] || isMedia(rel) || taken[dest] {
					continue
				}
				claimed[rel], taken[dest] = true, true
				targets[index].Companions = append(targets[index].Companions, mover.Companion{SourceRelPath: rel, DestRelPath: dest})
			}
		}
	}
	return targets
}

// movedFolders answers the folders, level folders above the files, that move as a whole: every file the rename names
// in or below one goes to the same new folder, a different one, and the folder holds no media or folders besides them.
func movedFolders(proposals []proposal, level int, listing folderListing, known map[string]bool) map[string]string {
	to := map[string]string{}
	mixed := map[string]bool{}
	children := map[string]map[string]bool{}
	for _, p := range proposals {
		old, moved := ancestor(p.file.RelPath, level), ancestor(p.named.RelPath, level)
		if old == "." || moved == "." {
			continue
		}
		seen, ok := to[old]
		if !ok {
			to[old] = moved
			children[old] = map[string]bool{}
			mixed[old] = slices.ContainsFunc(listing.files(old), func(entry fsx.DirEntry) bool {
				rel := path.Join(old, entry.Name)
				return isMedia(rel) && !known[rel]
			})
		} else if seen != moved {
			mixed[old] = true
		}
		if level > 0 {
			children[old][path.Base(ancestor(p.file.RelPath, level-1))] = true
		}
	}
	for old, moved := range to {
		if mixed[old] || old == moved && !crossRoot(proposals) {
			delete(to, old)
			continue
		}
		if level > 0 && slices.ContainsFunc(listing.all(old), func(entry fsx.DirEntry) bool {
			return entry.IsDir && !children[old][entry.Name]
		}) {
			delete(to, old)
		}
	}
	return to
}

// firstTargets is, for every folder above a target's file, the first target in or below it.
func firstTargets(targets []Target) map[string]int {
	first := map[string]int{}
	for index, target := range targets {
		for dir := path.Dir(target.CurrentRelPath); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if _, taken := first[dir]; taken {
				break
			}
			first[dir] = index
		}
	}
	return first
}

// longerOwner says another media file beside it, identified or not, has a longer name that the entry also begins
// with: it is that file's.
func longerOwner(entry, stem string, siblings []fsx.DirEntry) bool {
	for _, sibling := range siblings {
		if !isMedia(sibling.Name) {
			continue
		}
		other := stemOf(sibling.Name)
		if len(other) > len(stem) && strings.HasPrefix(entry, other) && startsEnding(entry[len(other):]) {
			return true
		}
	}
	return false
}

// startsEnding says what follows a file's name begins a companion's ending: an extension or a "-thumb"-like suffix.
func startsEnding(ending string) bool {
	return strings.HasPrefix(ending, ".") || strings.HasPrefix(ending, "-")
}

func isMedia(rel string) bool {
	kind := filekind.Of(rel)
	return kind == filekind.Audio || kind == filekind.Video
}

func stemOf(rel string) string {
	base := path.Base(rel)
	return strings.TrimSuffix(base, path.Ext(base))
}

// ancestor is the folder level folders above the file's own (0: its own).
func ancestor(rel string, level int) string {
	dir := path.Dir(rel)
	for range level {
		dir = path.Dir(dir)
	}
	return dir
}

// folderListing reads each folder once.
type folderListing struct {
	fsys    fsx.FS
	root    string
	folders map[string]folderEntries
}

type folderEntries struct {
	all, files []fsx.DirEntry
}

func (l folderListing) read(dir string) folderEntries {
	if entries, read := l.folders[dir]; read {
		return entries
	}
	all, err := l.fsys.ReadDir(path.Join(l.root, dir))
	if err != nil {
		all = nil
	}
	entries := folderEntries{all: all}
	for _, entry := range all {
		if !entry.IsDir {
			entries.files = append(entries.files, entry)
		}
	}
	l.folders[dir] = entries
	return entries
}

func (l folderListing) all(dir string) []fsx.DirEntry { return l.read(dir).all }

func (l folderListing) files(dir string) []fsx.DirEntry { return l.read(dir).files }

// crossRoot says the proposals go to another root, where even a folder of the same name is a move.
func crossRoot(proposals []proposal) bool {
	return len(proposals) > 0 && proposals[0].crossRoot
}
