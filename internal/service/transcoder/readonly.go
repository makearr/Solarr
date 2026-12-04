package transcoder

import "github.com/makearr/Solarr/internal/db/settings"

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
