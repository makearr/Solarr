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

// FilesCounters keeps the check figures: the sweep writes them, and a scan made for a page renews the duplicate one.
type FilesCounters interface {
	FilesCounts(ctx context.Context, categoryIDs []int64) (FilesCountFigures, error)
	RecordDuplicates(ctx context.Context, categoryID int64, groups int) error
}

// GetFilesCounts answers the check figures of the libraries the caller can read, or of one library with its media types.
func (s *Server) GetFilesCounts(w http.ResponseWriter, r *http.Request, params gen.GetFilesCountsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.filesCounters == nil {
		s.unavailable(w, "the counts are not available")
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
