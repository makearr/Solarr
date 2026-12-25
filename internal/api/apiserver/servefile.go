package apiserver

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// The headers a fetched file is checked against.
const (
	HeaderFileSize  = "X-Solarr-Size"
	HeaderQuickHash = "X-Solarr-Quick-Hash"
)

// serveLibraryFile sends a media object's bytes to a node or another instance: resumable by Range, and saying what the
// content is, so the receiver can tell a changed file from the one it began with.
func (s *Server) serveLibraryFile(w http.ResponseWriter, r *http.Request, mediaObjectID int64, access authz.Access) {
	file, ok := s.locateFile(w, r, access, mediaObjectID)
	if !ok {
		return
	}
	opened, err := s.fsys.Open(file.AbsolutePath)
	if err != nil {
		s.notFound(w, "the file is not on disk")
		return
	}
	defer func() { _ = opened.Close() }()
	info, err := s.fsys.Stat(file.AbsolutePath)
	if err != nil || (file.SizeBytes > 0 && info.Size != file.SizeBytes) {
		// A file that is no longer what the library describes is not handed on under its old identity.
		s.notFound(w, "the file is not on disk")
		return
	}
	s.sendIdentified(w, r, file.AbsolutePath, opened, info, file.QuickHash)
}

// sendIdentified sends an opened file with what the receiver checks it against.
func (s *Server) sendIdentified(w http.ResponseWriter, r *http.Request, name string, opened fsx.File, info fsx.FileInfo, quickHash string) {
	if quickHash != "" {
		w.Header().Set("ETag", fmt.Sprintf(`"%d-%s"`, info.Size, quickHash))
		w.Header().Set(HeaderQuickHash, quickHash)
	}
	w.Header().Set(HeaderFileSize, strconv.FormatInt(info.Size, 10))
	s.sendFile(w, r, name, opened, info)
}
