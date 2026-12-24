package nodes

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// ErrOutsideRoot refuses a ref that does not stay inside its root folder.
var ErrOutsideRoot = errors.New("nodes: path leaves its root folder")

// ErrUnmapped is a ref into a root folder this machine has no path for.
var ErrUnmapped = errors.New("nodes: root folder has no path here")

// Mapping is where each root folder is on one machine.
type Mapping struct {
	Roots map[int64]string
	// Resolve follows symlinks on the machine; set it where refs arrive from elsewhere, and a link leaving the root is refused.
	Resolve func(name string) (string, error)
}

// Path is the absolute path a ref names here.
func (m Mapping) Path(ref Ref) (string, error) {
	root, found := m.Roots[ref.Root]
	if !found || !path.IsAbs(root) {
		return "", fmt.Errorf("%w: %d", ErrUnmapped, ref.Root)
	}
	root = path.Clean(root)
	if ref.Rel == "" || path.IsAbs(ref.Rel) {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, ref.Rel)
	}
	joined := path.Join(root, ref.Rel)
	if !below(root, joined) {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, ref.Rel)
	}
	if m.Resolve == nil {
		return joined, nil
	}
	realRoot, err := m.Resolve(root)
	if err != nil {
		return "", fmt.Errorf("nodes: resolve %q: %w", root, err)
	}
	actual, err := m.Resolve(joined)
	if err != nil {
		// A file still to be written is checked by its folder.
		folder, folderErr := m.Resolve(path.Dir(joined))
		if folderErr != nil {
			return "", fmt.Errorf("nodes: resolve %q: %w", joined, err)
		}
		actual = path.Join(folder, path.Base(joined))
	}
	if !below(realRoot, actual) {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, ref.Rel)
	}
	return joined, nil
}

// Ref is the ref of an absolute path, the innermost root winning; a path under no root has none and is worked on here.
func (m Mapping) Ref(name string) (Ref, bool) {
	name = path.Clean(name)
	var best Ref
	longest := 0
	for id, root := range m.Roots {
		if !path.IsAbs(root) {
			continue
		}
		root = path.Clean(root)
		if !below(root, name) || len(root) < longest || (len(root) == longest && id > best.Root) {
			continue
		}
		longest, best = len(root), Ref{Root: id, Rel: strings.TrimPrefix(strings.TrimPrefix(name, root), "/")}
	}
	return best, longest > 0
}

// below says whether name is strictly inside root.
func below(root, name string) bool {
	return name != root && strings.HasPrefix(name, strings.TrimSuffix(root, "/")+"/")
}
