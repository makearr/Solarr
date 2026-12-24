package apiserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// FileUser previews, and on apply queues, the use of a chosen file for a missing track.
type FileUser interface {
	UseFile(ctx context.Context, workID, partID int64, request gen.UseFileRequest) (gen.UseFilePreview, error)
}

// ErrFileMismatch is a file that looks like another track, applied without saying to use it anyway.
var ErrFileMismatch = errors.New("apiserver: this file looks like another track")

// ErrFileUnread is a chosen file whose reading did not finish in time.
var ErrFileUnread = errors.New("apiserver: reading the file did not finish in time; nothing was placed, try again")

// UseFileForPart implements POST /works/{id}/parts/{partId}/use-file.
func (s *Server) UseFileForPart(w http.ResponseWriter, r *http.Request, id, partID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.fileUser == nil {
		s.unavailable(w, "using a file is not available")
		return
	}
	var body gen.UseFileForPartJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	preview, err := s.fileUser.UseFile(r.Context(), id, partID, body)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, preview)
}
