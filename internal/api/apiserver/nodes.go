package apiserver

import (
	"cmp"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/hub"
)

// nodeLanes are the lanes a worker node can have; books are converted on the instance.
var nodeLanes = []string{"cpu", "gpu", "audio"}

// mainNodeName is what this instance is called among its nodes until a person names it.
const mainNodeName = "Main"

// ListNodes lists every node, this instance first. Administrator only.
func (s *Server) ListNodes(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	out := []gen.Node{}
	for _, node := range s.auth.Settings.Snapshot().Nodes() {
		out = append(out, s.nodeView(node))
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// adminNode finds the node an administrator's request names.
func (s *Server) adminNode(w http.ResponseWriter, r *http.Request, id int64) (settings.Node, bool) {
	if !s.requireAdministrator(w, r) {
		return settings.Node{}, false
	}
	node, found := s.auth.Settings.Snapshot().NodeByID(id)
	if !found {
		s.notFound(w, "there is no such node")
		return settings.Node{}, false
	}
	return node, true
}

// remoteNode is adminNode for what only a worker node has.
func (s *Server) remoteNode(w http.ResponseWriter, r *http.Request, id int64) (settings.Node, bool) {
	node, ok := s.adminNode(w, r, id)
	if !ok {
		return node, false
	}
	if node.Builtin || s.nodes == nil {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "this is not something this instance can do to itself")
		return node, false
	}
	return node, true
}

// answerNode tells the broker and the node of a change and answers the node as it is now.
func (s *Server) answerNode(w http.ResponseWriter, id int64, err error) {
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.nodes != nil {
		s.nodes.Reschedule()
		s.nodes.Hub.Wake(id)
	}
	node, found := s.auth.Settings.Snapshot().NodeByID(id)
	if !found {
		s.notFound(w, "there is no such node")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.nodeView(node))
}

// GetNode answers one node.
func (s *Server) GetNode(w http.ResponseWriter, r *http.Request, id int64) {
	if node, ok := s.adminNode(w, r, id); ok {
		writeJSON(w, s.logger, http.StatusOK, s.nodeView(node))
	}
}

// UpdateNode changes what a node may do.
func (s *Server) UpdateNode(w http.ResponseWriter, r *http.Request, id int64) {
	node, ok := s.adminNode(w, r, id)
	if !ok {
		return
	}
	var body gen.NodeUpdate
	if !s.decodeBody(w, r, maxUserBody, &body, "expected the fields to change") {
		return
	}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if name == "" || len([]rune(name)) > maxInstanceName {
			s.badRequest(w, "name is 1 to 80 characters")
			return
		}
		if node.Builtin {
			// One name for this machine, here and towards other instances.
			if err := s.auth.Settings.SetInstanceName(r.Context(), s.wall, name); err != nil {
				writeError(w, s.logger, err)
				return
			}
		} else {
			node.Name = name
		}
	}
	if body.Priority != nil {
		node.Priority = *body.Priority
	}
	if body.Priorities != nil {
		node.Priorities = *body.Priorities
		if !knownGroups(sortedKeys(node.Priorities)) {
			s.badRequest(w, "priorities name groups of work")
			return
		}
	}
	if body.MaxParallel != nil {
		// Zero is no limit of its own, which only this instance, bounded by its job pools, can do without.
		lowest := 1
		if node.Builtin {
			lowest = 0
		}
		if *body.MaxParallel < lowest || *body.MaxParallel > 64 {
			s.badRequest(w, "parallel work is 1 to 64; 0 on this instance is no limit of its own")
			return
		}
		node.MaxParallel = *body.MaxParallel
	}
	if body.Groups != nil {
		node.Groups = *body.Groups
		if !knownGroups(sortedKeys(node.Groups)) {
			s.badRequest(w, "groups name groups of work")
			return
		}
	}
	if body.Lanes != nil {
		if node.Builtin {
			s.badRequest(w, "this instance's lanes are the transcode settings")
			return
		}
		for lane, limit := range *body.Lanes {
			if !slices.Contains(nodeLanes, lane) || limit < 0 || limit > 64 {
				s.badRequest(w, "lanes are cpu, gpu and audio, each 0 to 64")
				return
			}
		}
		node.Lanes = *body.Lanes
	}
	if body.AllowTransfer != nil {
		node.AllowTransfer = *body.AllowTransfer
	}
	s.answerNode(w, id, s.auth.Settings.SaveNode(r.Context(), node))
}

func knownGroups(names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(nodes.Groups, nodes.Group(name)) })
}

// DeleteNode forgets a node that holds no work.
func (s *Server) DeleteNode(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.remoteNode(w, r, id); !ok {
		return
	}
	if len(s.nodes.Hub.Working(id)) > 0 {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "the node holds work; stop it first")
		return
	}
	if err := s.auth.Settings.DeleteNode(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.nodes.Hub.Forget(id)
	s.nodes.Reschedule()
	w.WriteHeader(http.StatusNoContent)
}

// ApproveNode lets a node work.
func (s *Server) ApproveNode(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.remoteNode(w, r, id); ok {
		s.answerNode(w, id, s.auth.Settings.SetNodeState(r.Context(), id, settings.NodeEnabled))
	}
}

// DisableNode stops using a node and takes its work away.
func (s *Server) DisableNode(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.remoteNode(w, r, id); !ok {
		return
	}
	err := s.auth.Settings.SetNodeState(r.Context(), id, settings.NodeDisabled)
	if err == nil {
		s.nodes.Hub.StopWork(id)
	}
	s.answerNode(w, id, err)
}

// PauseNode gives a node no new work.
func (s *Server) PauseNode(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.adminNode(w, r, id); ok {
		s.answerNode(w, id, s.auth.Settings.SetNodePaused(r.Context(), id, true))
	}
}

// ResumeNode gives a paused node work again.
func (s *Server) ResumeNode(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.adminNode(w, r, id); ok {
		s.answerNode(w, id, s.auth.Settings.SetNodePaused(r.Context(), id, false))
	}
}

// StopWorkNode hands what a node runs to other nodes.
func (s *Server) StopWorkNode(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.remoteNode(w, r, id); ok {
		s.nodes.Hub.StopWork(id)
		s.answerNode(w, id, nil)
	}
}

// DetectNode has a node look for its folders again.
func (s *Server) DetectNode(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.remoteNode(w, r, id); ok {
		s.nodes.Hub.Detect(id)
		s.answerNode(w, id, nil)
	}
}

// SetNodePath names a folder on a node by hand, or keeps the node off it.
func (s *Server) SetNodePath(w http.ResponseWriter, r *http.Request, id, rootFolderID int64) {
	if _, ok := s.remoteNode(w, r, id); !ok {
		return
	}
	var body gen.NodePathUpdate
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a path or disabled") {
		return
	}
	if _, found := s.auth.Settings.Snapshot().RootFolder(rootFolderID); !found {
		s.notFound(w, "there is no such root folder")
		return
	}
	disabled := body.Disabled != nil && *body.Disabled
	folder := ""
	if body.Path != nil {
		folder = strings.TrimSpace(*body.Path)
	}
	if !disabled {
		if !path.IsAbs(folder) {
			s.badRequest(w, "path is the folder's absolute path on the node")
			return
		}
		folder = path.Clean(folder)
	}
	s.answerNode(w, id, s.auth.Settings.SetNodePath(r.Context(), id, rootFolderID, folder, disabled))
}

// ResetNodePath gives a folder back to detection.
func (s *Server) ResetNodePath(w http.ResponseWriter, r *http.Request, id, rootFolderID int64) {
	if _, ok := s.remoteNode(w, r, id); !ok {
		return
	}
	err := s.auth.Settings.ResetNodePath(r.Context(), id, rootFolderID)
	if err == nil {
		s.nodes.Hub.Detect(id)
	}
	s.answerNode(w, id, err)
}

func (s *Server) nodeView(node settings.Node) gen.Node {
	snapshot := s.auth.Settings.Snapshot()
	view := gen.Node{
		Id: node.ID, Name: node.Name, Builtin: node.Builtin, State: gen.NodeState(node.State), Paused: node.Paused,
		Presence: gen.NodePresenceOnline, Priority: node.Priority, Priorities: map[string]int{}, MaxParallel: node.MaxParallel,
		Groups: map[string]bool{}, Lanes: map[string]int{}, LanesManual: map[string]int{}, AllowTransfer: node.AllowTransfer, Version: node.Version,
		Engines: []string{}, Outdated: []string{}, Running: []gen.NodeWork{}, Paths: []gen.NodePath{},
	}
	maps.Copy(view.Priorities, node.Priorities)
	maps.Copy(view.Groups, node.Groups)
	maps.Copy(view.LanesManual, node.Lanes)
	if node.Problem != "" {
		problem := gen.NodeProblem(node.Problem)
		view.Problem = &problem
	}
	if node.Builtin {
		view.Name, view.Version = cmp.Or(snapshot.InstanceName(), mainNodeName), s.build.Version
		if s.nodes != nil {
			machine := s.nodes.Machine()
			view.Engines = append(view.Engines, machine.Engines...)
			view.CpuCores, view.GpuEngines = machine.Cores, machine.GPUPlaces
			for _, lane := range nodeLanes {
				view.Lanes[lane] = machine.Lanes[lane]
			}
			view.Running = append(view.Running, workViews(s.nodes.Local(node.ID))...)
		}
		return view
	}
	hardware := ParseNodeHardware(node.Hardware)
	view.Engines = append(view.Engines, hardware.Engines()...)
	view.CpuCores, view.GpuEngines, view.Lanes = hardware.Cores, hardware.GPUPlaces(), hardware.Lanes(node.Lanes)
	view.Presence = gen.NodePresenceOffline
	if !node.LastSeenAt.IsZero() {
		seen := node.LastSeenAt
		view.LastSeenAt = &seen
	}
	if s.nodes != nil {
		status := s.nodes.Hub.Status(node.ID)
		view.Presence, view.TempFree = gen.NodePresence(status.Presence), status.TempFree
		if !status.LastContact.IsZero() {
			view.LastSeenAt = &status.LastContact
		}
		view.Outdated = outdated(s.nodes.Tools(), node.Tools)
		view.Running = append(view.Running, workViews(s.nodes.Hub.Working(node.ID))...)
	}
	paths := snapshot.NodePaths(node.ID)
	for _, root := range snapshot.RootFolders() {
		row := gen.NodePath{RootFolderId: root.ID, RootPath: root.Path, Source: gen.NodePathSourceNone, State: gen.NodePathStateUnknown}
		if at := slices.IndexFunc(paths, func(one settings.NodePath) bool { return one.RootFolderID == root.ID }); at >= 0 {
			one := paths[at]
			row.Path, row.Source, row.State = one.Path, gen.NodePathSource(one.Source), gen.NodePathState(one.State)
			row.Writable, row.Verified = one.Writable, one.Verified
		}
		view.Paths = append(view.Paths, row)
	}
	return view
}

func workViews(works []hub.Work) []gen.NodeWork {
	views := make([]gen.NodeWork, len(works))
	for index, work := range works {
		views[index] = gen.NodeWork{Kind: string(work.Kind), Group: string(work.Group), File: work.File, Done: work.Done, Total: work.Total}
		if work.Lane != "" {
			lane := gen.NodeWorkLane(work.Lane)
			views[index].Lane = &lane
		}
	}
	return views
}

// GetNodeSettings answers the protocol's waits.
func (s *Server) GetNodeSettings(w http.ResponseWriter, r *http.Request) {
	if s.requireAdministrator(w, r) {
		writeJSON(w, s.logger, http.StatusOK, s.nodeWaits())
	}
}

// SaveNodeSettings stores the protocol's waits.
func (s *Server) SaveNodeSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.NodeSettings
	if !s.decodeBody(w, r, maxUserBody, &body, "expected the three waits in seconds") {
		return
	}
	if body.PollWaitSeconds < 1 || body.PollWaitSeconds > 50 || body.UnreachableSeconds < 10 || body.UnreachableSeconds > 3600 ||
		body.OfflineGraceSeconds < max(30, body.UnreachableSeconds) || body.OfflineGraceSeconds > 86400 {
		s.badRequest(w, "poll wait is 1 to 50 s, unreachable 10 to 3600 s, offline 30 to 86400 s and not below unreachable")
		return
	}
	if err := s.auth.Settings.SetNodeWaits(r.Context(), s.wall, body.PollWaitSeconds, body.UnreachableSeconds, body.OfflineGraceSeconds); err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.nodeWaits())
}

func (s *Server) nodeWaits() gen.NodeSettings {
	snapshot := s.auth.Settings.Snapshot()
	return gen.NodeSettings{
		PollWaitSeconds:     int(snapshot.NodePollWait().Seconds()),
		UnreachableSeconds:  int(snapshot.NodeUnreachable().Seconds()),
		OfflineGraceSeconds: int(snapshot.NodeOfflineGrace().Seconds()),
	}
}
