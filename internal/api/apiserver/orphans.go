package apiserver

import (
	"context"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// OrphanPreviewer says what the clean-up of Solarr's download categories would recycle now.
type OrphanPreviewer interface {
	PreviewOrphans(ctx context.Context) (gen.OrphanPreview, error)
}

// GetOrphanCleanup answers whether unclaimed downloads are recycled, and what is left alone.
func (s *Server) GetOrphanCleanup(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	ignored := snapshot.OrphanIgnored()
	if ignored == nil {
		ignored = []string{}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.OrphanCleanup{Enabled: snapshot.OrphanCleanup(), Ignored: ignored})
}

// SetOrphanCleanup stores the switch and the ignore list.
func (s *Server) SetOrphanCleanup(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var request gen.OrphanCleanup
	if !s.decodeBody(w, r, maxUserBody, &request, "expected a JSON object with enabled and ignored") {
		return
	}
	if err := s.auth.Settings.SetOrphanCleanup(r.Context(), s.auth.Clock, request.Enabled, request.Ignored); err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.GetOrphanCleanup(w, r)
}

// PreviewOrphanCleanup lists what would be recycled; it changes nothing.
func (s *Server) PreviewOrphanCleanup(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	preview, err := s.orphans.PreviewOrphans(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, preview)
}
