package apiserver

import (
	"context"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// FilesCountFigures is how many files wait on each Manage > Files check; nil is a figure never counted.
type FilesCountFigures struct {
	Unidentified, Duplicates, Defective, BelongsElsewhere *int64
}

// FilesCounters reads the check figures the counter sweep keeps, summed over the libraries.
type FilesCounters interface {
	FilesCounts(ctx context.Context, categoryIDs []int64) (FilesCountFigures, error)
}

// GetFilesCounts answers the check figures of the libraries the caller can read, or of one library with its media types.
func (s *Server) GetFilesCounts(w http.ResponseWriter, r *http.Request, params gen.GetFilesCountsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.filesCounters == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "the counts are not available")
		return
	}
	_, categoryIDs, err := s.libraryVisibility(access, params.CategoryId, true, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	figures, err := s.filesCounters.FilesCounts(r.Context(), categoryIDs)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.FilesCounts{
		Unidentified: figures.Unidentified, Duplicates: figures.Duplicates, Defective: figures.Defective, BelongsElsewhere: figures.BelongsElsewhere,
	})
}
