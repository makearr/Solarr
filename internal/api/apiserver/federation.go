package apiserver

import (
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/nodes"
)

// GetFederationHello says who answers and what it speaks.
func (s *Server) GetFederationHello(w http.ResponseWriter, _ *http.Request) {
	view := s.instanceView()
	writeJSON(w, s.logger, http.StatusOK, gen.FederationHello{
		Id: view.Id, Name: view.Name, Version: view.Version, Protocol: nodes.Protocol,
		Time: s.wall.Now().UTC(), AcceptChanges: s.auth.Settings.Snapshot().AcceptChanges(),
	})
}
