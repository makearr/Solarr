package apiserver

import (
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

// GetPoolSizes answers the worker count each sizable pool will run with at the next start.
func (s *Server) GetPoolSizes(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	answer := gen.PoolSizes{Pools: make([]gen.PoolSize, 0, len(settings.PoolSizeDefs))}
	for _, def := range settings.PoolSizeDefs {
		answer.Pools = append(answer.Pools, gen.PoolSize{Pool: def.Pool, Size: snapshot.PoolSize(def.Pool), Default: def.Default})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// SetPoolSize stores one pool's worker count; the dispatcher reads it at start.
func (s *Server) SetPoolSize(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var request gen.PoolSize
	if !s.decodeBody(w, r, maxUserBody, &request, "expected a JSON object with pool and size") {
		return
	}
	if err := s.auth.Settings.SetPoolSize(r.Context(), s.auth.Clock, request.Pool, request.Size); err != nil {
		s.writeSettingsProblem(w, err, "The pool size has problems", "the pool size", "Nothing was changed.")
		return
	}
	s.GetPoolSizes(w, r)
}
