package apiserver

import (
	"net/http"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/nodes"
)

const maxInstanceName = 80

// GetSystemInstance says who this installation is.
func (s *Server) GetSystemInstance(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.logger, http.StatusOK, s.instanceView())
}

// UpdateSystemInstance renames this instance. Administrator only.
func (s *Server) UpdateSystemInstance(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body struct {
		Name          *string `json:"name"`
		AcceptChanges *bool   `json:"accept_changes"`
	}
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with name or accept_changes") {
		return
	}
	if body.Name == nil && body.AcceptChanges == nil {
		s.badRequest(w, "name or accept_changes is required")
		return
	}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if len([]rune(name)) > maxInstanceName {
			s.badRequest(w, "name is at most 80 characters")
			return
		}
		if err := s.auth.Settings.SetInstanceName(r.Context(), s.wall, name); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if body.AcceptChanges != nil {
		if err := s.auth.Settings.SetAcceptChanges(r.Context(), s.wall, *body.AcceptChanges); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	writeJSON(w, s.logger, http.StatusOK, s.instanceView())
}

func (s *Server) instanceView() gen.Instance {
	snapshot := s.auth.Settings.Snapshot()
	view := gen.Instance{
		Id: snapshot.InstanceID(), Name: snapshot.InstanceName(), DefaultName: s.hostName,
		Version: s.build.Version, Protocol: nodes.Protocol, Role: gen.InstanceRoleMain, AcceptChanges: snapshot.AcceptChanges(),
	}
	if view.Name == "" {
		view.Name = s.hostName
	}
	return view
}
