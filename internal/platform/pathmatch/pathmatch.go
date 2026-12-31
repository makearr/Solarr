// Package pathmatch finds where another instance's library folder is on this machine, by looking known files up.
// The same path does not prove the same folder, and another path does not rule it out.
package pathmatch

import (
	"cmp"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Sample is one known file of a root folder.
type Sample struct {
	RelPath   string `json:"rel_path"`
	SizeBytes int64  `json:"size_bytes"`
	QuickHash string `json:"quick_hash"`
}

// RootSample is one root folder as its owner describes it.
type RootSample struct {
	RootFolderID int64    `json:"root_folder_id"`
	Path         string   `json:"path"`
	Samples      []Sample `json:"samples"`
	// Proof is nil where the owner could not write one, so that nothing found can be told from a copy.
	Proof *Proof `json:"proof,omitempty"`
}

// Hasher takes a file's quick hash; the two sides must use the same one.
type Hasher func(fsys fsx.FS, name string, size int64) (string, error)

// State is what a search found.
type State string

// The findings.
const (
	// Mapped: the folder is here, at Path.
	Mapped State = "mapped"
	// Unmapped: no candidate holds the files.
	Unmapped State = "unmapped"
	// Unknown: there is nothing to look for, so nothing is mapped.
	Unknown State = "unknown"
)

// Finding is the outcome for one root folder.
type Finding struct {
	State State
	Path  string
	// Proven says the folder at Path is the owner's very folder; without it only the content agrees.
	Proven bool
	// Ambiguous says more than one folder here holds the files.
	Ambiguous bool
}

// minHashed is how many samples must have their content compared, where there are as many.
const minHashed = 3

// Match looks for a root folder among candidates: the samples' content, and the owner's proof where there is one, since a
// copy has the same content. The identical path wins, then like-named folders. settle waits between looks for the proof.
func Match(fsys fsx.FS, hash Hasher, root RootSample, candidates []string, settle func(time.Duration)) Finding {
	if len(root.Samples) == 0 {
		return Finding{State: Unknown}
	}
	var found []string
	for _, candidate := range candidates {
		if !path.IsAbs(candidate) || !holds(fsys, hash, candidate, root.Samples) {
			continue
		}
		found = append(found, path.Clean(candidate))
	}
	found = dedupe(found)
	proven := false
	if root.Proof != nil && len(found) > 0 {
		found, proven = provenOf(fsys, *root.Proof, found, settle), true
	}
	if len(found) == 0 {
		return Finding{State: Unmapped}
	}
	same := path.Clean(root.Path)
	slices.SortFunc(found, func(a, b string) int {
		return cmp.Or(cmp.Compare(alike(b, same), alike(a, same)), cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
	if proven {
		return Finding{State: Mapped, Path: found[0], Proven: true}
	}
	if len(found) > 1 && found[0] != same && alike(found[0], same) == alike(found[1], same) {
		return Finding{State: Unknown, Ambiguous: true}
	}
	return Finding{State: Mapped, Path: found[0], Ambiguous: len(found) > 1}
}

func provenOf(fsys fsx.FS, proof Proof, found []string, settle func(time.Duration)) []string {
	for try := range proofTries {
		if try > 0 {
			settle(proofSettle)
		}
		var same []string
		for _, folder := range found {
			if shows(fsys, folder, proof) {
				same = append(same, folder)
			}
		}
		if len(same) > 0 {
			return same
		}
	}
	return nil
}

// alike counts the folder names two paths share, from the end; the same path counts most.
func alike(a, b string) int {
	if a == b {
		return math.MaxInt
	}
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	shared := 0
	for shared < min(len(as), len(bs)) && as[len(as)-1-shared] == bs[len(bs)-1-shared] {
		shared++
	}
	return shared
}

func dedupe(paths []string) []string {
	slices.Sort(paths)
	return slices.Compact(paths)
}

// present says whether the sample is there with the right size.
func present(fsys fsx.FS, folder string, sample Sample) bool {
	name := path.Join(folder, sample.RelPath)
	if !strings.HasPrefix(name, strings.TrimSuffix(folder, "/")+"/") {
		return false
	}
	info, err := fsys.Stat(name)
	return err == nil && !info.IsDir && info.Size == sample.SizeBytes
}

func holds(fsys fsx.FS, hash Hasher, folder string, samples []Sample) bool {
	// A folder that has neither of the first two is not worth the rest.
	if !present(fsys, folder, samples[0]) && (len(samples) < 2 || !present(fsys, folder, samples[1])) {
		return false
	}
	there, compared := 0, 0
	for _, sample := range samples {
		if !present(fsys, folder, sample) {
			continue
		}
		there++
		if compared < minHashed || sample.QuickHash != "" {
			got, err := hash(fsys, path.Join(folder, sample.RelPath), sample.SizeBytes)
			if err != nil || got != sample.QuickHash {
				return false
			}
			compared++
		}
	}
	return there*5 >= len(samples)*4 && compared >= min(minHashed, len(samples)*4/5)
}

// Mount is one mounted filesystem.
type Mount struct{ Point, Type string }

const mountInfoFile = "/proc/self/mountinfo"

// Mounts reads the machine's mount table.
func Mounts(fsys fsx.FS) ([]Mount, error) {
	file, err := fsys.Open(mountInfoFile)
	if err != nil {
		return nil, fmt.Errorf("pathmatch: mount table: %w", err)
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("pathmatch: mount table: %w", err)
	}
	return parseMounts(string(content)), nil
}

func parseMounts(content string) []Mount {
	var mounts []Mount
	for line := range strings.Lines(content) {
		before, after, split := strings.Cut(line, " - ")
		fields, rest := strings.Fields(before), strings.Fields(after)
		if !split || len(fields) < 5 || len(rest) == 0 {
			continue
		}
		mounts = append(mounts, Mount{Point: unescape(fields[4]), Type: rest[0]})
	}
	return mounts
}

// unescape undoes the table's octal escapes, a space in a folder name being \040.
func unescape(field string) string {
	if !strings.Contains(field, `\`) {
		return field
	}
	var out strings.Builder
	for i := 0; i < len(field); i++ {
		if field[i] == '\\' && i+3 < len(field) {
			if code, err := strconv.ParseUint(field[i+1:i+4], 8, 8); err == nil {
				out.WriteByte(byte(code))
				i += 3
				continue
			}
		}
		out.WriteByte(field[i])
	}
	return out.String()
}

// system says whether a mount can hold no library.
func system(mount Mount) bool {
	switch mount.Type {
	case "proc", "sysfs", "devtmpfs", "tmpfs", "mqueue", "devpts", "securityfs", "debugfs", "tracefs", "bpf":
		return true
	case "overlay":
		return mount.Point == "/"
	}
	return strings.HasPrefix(mount.Type, "cgroup")
}

// Local says whether the folder lies on a disk of this machine rather than a network share.
func Local(mounts []Mount, folder string) bool {
	best := Mount{}
	for _, mount := range mounts {
		within := folder == mount.Point || strings.HasPrefix(folder, strings.TrimSuffix(mount.Point, "/")+"/")
		if within && len(mount.Point) >= len(best.Point) {
			best = mount
		}
	}
	switch {
	case best.Type == "":
		return false
	case strings.HasPrefix(best.Type, "nfs"), best.Type == "cifs", best.Type == "smb3", best.Type == "9p", best.Type == "ceph",
		best.Type == "fuse.sshfs", best.Type == "fuse.rclone", best.Type == "glusterfs", best.Type == "fuse.glusterfs":
		return false
	}
	return true
}

// Bounds of the folders a search looks into.
const (
	candidateDepth = 2
	maxCandidates  = 2000
)

// Candidates are the folders worth looking in: the identical path, every mounted folder and what lies up to two levels
// below it, and extra ones a person named.
func Candidates(fsys fsx.FS, sameAs string, extra []string) ([]string, error) {
	mounts, err := Mounts(fsys)
	if err != nil {
		return nil, err
	}
	var folders []string
	seen := map[string]bool{}
	add := func(folder string) bool {
		if !path.IsAbs(folder) || seen[folder] || len(folders) >= maxCandidates {
			return false
		}
		seen[folder] = true
		folders = append(folders, folder)
		return true
	}
	add(path.Clean(sameAs))
	for _, one := range extra {
		add(path.Clean(one))
	}
	var level []string
	for _, mount := range mounts {
		if !system(mount) && add(mount.Point) {
			level = append(level, mount.Point)
		}
	}
	for range candidateDepth {
		var next []string
		for _, folder := range level {
			if len(folders) >= maxCandidates {
				break
			}
			entries, err := fsys.ReadDir(folder)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if child := path.Join(folder, entry.Name); entry.IsDir && add(child) {
					next = append(next, child)
				}
			}
		}
		level = next
	}
	return folders, nil
}

// probeName is the file Writable makes and removes.
const probeName = ".solarr-write-probe"

// Writable says whether this machine may write in the root's recycle-bin folder; it is not asked of a read-only root.
func Writable(fsys fsx.FS, root, binDir string) bool {
	folder := path.Join(root, binDir)
	if err := fsys.MkdirAll(folder, 0o755); err != nil {
		return false
	}
	name := path.Join(folder, probeName)
	file, err := fsys.Create(name)
	if err != nil {
		return false
	}
	if err := file.Close(); err != nil {
		return false
	}
	return fsys.Remove(name) == nil
}
