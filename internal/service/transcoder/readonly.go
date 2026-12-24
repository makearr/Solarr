package transcoder

import (
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// WaitReadOnly is why a file on a root nothing can be written to is not started.
const WaitReadOnly = "read_only"

// writableRoot says a conversion may be written to the root: the capacity probe found it writable and nobody made it read-only.
func writableRoot(root settings.RootFolder) bool {
	return root.Online && root.Writable && !root.ReadOnly
}

// canConvertOn says a file on the root can be converted: its root is writable, or the library has another writable root
// the converted copy goes to while the original stays where it is.
func (s *Service) canConvertOn(categoryID, rootID int64) bool {
	if root, known := s.Settings.RootFolder(rootID); known && writableRoot(root) {
		return true
	}
	for _, other := range s.Settings.RootFolders(categoryID) {
		if other.ID != rootID && writableRoot(other) {
			return true
		}
	}
	return false
}

// readOnlyRoots are the roots of the libraries nothing can be converted on.
func (s *Service) readOnlyRoots(libraries []settings.TranscodeLibrary) map[int64]bool {
	blocked := map[int64]bool{}
	for _, one := range libraries {
		for _, root := range s.Settings.RootFolders(one.CategoryID) {
			if root.Online && !s.canConvertOn(one.CategoryID, root.ID) {
				blocked[root.ID] = true
			}
		}
	}
	return blocked
}

// copyChoice is which of a file's paths to convert, or why none can be.
type copyChoice int

const (
	copyChosen copyChoice = iota
	copyMissing
	copyLinked
	copyReadOnly
)

// convertiblePath picks the copy to convert from a file's paths that are not missing: the only one, else the only one on a writable
// root, so a file held on a read-only mount and on a writable root converts the writable one and the result lands there.
func (s *Service) convertiblePath(paths []library.ObjectPath) (library.ObjectPath, copyChoice) {
	present := slices.DeleteFunc(slices.Clone(paths), func(one library.ObjectPath) bool { return one.Missing })
	switch len(present) {
	case 0:
		return library.ObjectPath{}, copyMissing
	case 1:
		return present[0], copyChosen
	}
	var writable []library.ObjectPath
	for _, one := range present {
		if root, known := s.Settings.RootFolder(one.RootFolderID); known && writableRoot(root) {
			writable = append(writable, one)
		}
	}
	switch len(writable) {
	case 0:
		return library.ObjectPath{}, copyReadOnly
	case 1:
		return writable[0], copyChosen
	}
	return library.ObjectPath{}, copyLinked
}
