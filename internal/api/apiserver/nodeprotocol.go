package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/hub"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// NodeMachine is a machine's conversion hardware and the limits in force on it, by lane.
type NodeMachine struct {
	Engines          []string
	Cores, GPUPlaces int
	Lanes            map[string]int
}

// Nodes is what the worker node screens and protocol need beside the settings; without it there are no remote nodes.
type Nodes struct {
	Hub *hub.Hub
	// Samples are known files of a root folder, which a node looks its own path up by.
	Samples func(ctx context.Context, root int64) ([]pathmatch.Sample, error)
	// Prove writes a proof into a root folder, nil where this instance may not write there.
	Prove func(settings.RootFolder) *pathmatch.Proof
	// Changed rescans folders a node saw change; full asks for a scan of the root.
	Changed func(ctx context.Context, root int64, directories []string, full bool) error
	// Reschedule looks at the waiting errands again.
	Reschedule func()
	// Tools are the tool versions of this instance, by group of work.
	Tools func() map[string]string
	// Machine is what this instance converts with.
	Machine func() NodeMachine
	// Local is what this instance runs itself.
	Local func(builtin int64) []hub.Work
	// ReadOnly says no library may be written now.
	ReadOnly func() bool
}

const (
	// maxNodeBody bounds a node's message; a sweep's batch of a thousand long paths stays well under it.
	maxNodeBody = 8 << 20
	// maxNodeChanges is how many folders one report names before the root is scanned instead.
	maxNodeChanges = 500
)

// pairedKey says whether a key is the one an active pairing calls in with.
func (s *Server) pairedKey(id int64) bool {
	return slices.ContainsFunc(s.auth.Settings.Snapshot().Peers(), func(peer settings.Peer) bool {
		return peer.InboundKeyID == id && peer.State == settings.PeerActive
	})
}

// nodeCaller admits a worker node's key, a paired instance's, or an administrator's full one, and answers which key it is.
func (s *Server) nodeCaller(w http.ResponseWriter, r *http.Request) (int64, bool) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return 0, false
	}
	admin := access.Role() == settings.RoleAdmin
	// A node is handed any library's files, so a key that only sees some is not enough.
	allowed := access.Purpose() == settings.KeyNode || (access.Purpose() == settings.KeyFull && admin) ||
		(access.Purpose() == settings.KeyFederation && admin && s.pairedKey(access.KeyID()))
	if access.KeyID() == 0 || !allowed {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "worker nodes sign in with an API key for nodes")
		return 0, false
	}
	if s.nodes == nil {
		s.unavailable(w, "this instance takes no worker nodes")
		return 0, false
	}
	return access.KeyID(), true
}

// knownNode is the node a message names, provided it came with that node's key.
func (s *Server) knownNode(w http.ResponseWriter, instanceID string, key int64) (settings.Node, bool) {
	for _, node := range s.auth.Settings.Snapshot().Nodes() {
		if node.InstanceID == instanceID && !node.Builtin && node.KeyID == key {
			return node, true
		}
	}
	writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Not registered", "register first")
	return settings.Node{}, false
}

// outdated are the groups whose tools differ between this instance and a node.
func outdated(mine, theirs map[string]string) []string {
	out := []string{}
	for _, group := range nodes.Groups {
		if mine[string(group)] != theirs[string(group)] {
			out = append(out, string(group))
		}
	}
	return out
}

// RegisterNode notes what a node says of itself.
func (s *Server) RegisterNode(w http.ResponseWriter, r *http.Request) {
	key, ok := s.nodeCaller(w, r)
	if !ok {
		return
	}
	var body gen.NodeRegistration
	if !s.decodeBody(w, r, maxNodeBody, &body, "expected a node registration") {
		return
	}
	if len(body.InstanceId) < 8 || len(body.InstanceId) > 64 {
		s.badRequest(w, "instance_id is 8 to 64 characters")
		return
	}
	name := []rune(strings.TrimSpace(body.Name))
	hardware, err := json.Marshal(NodeHardware{Encoders: body.Encoders, Cores: derefOr(body.CpuCores, 0), EncodeEngines: derefOr(body.GpuEngines, 0)})
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	registration := settings.NodeRegistration{
		InstanceID: body.InstanceId, Name: string(name[:min(len(name), maxInstanceName)]), Version: body.Version,
		Hardware: string(hardware), Tools: body.Tools, KeyID: key,
	}
	incompatible := body.Protocol != nodes.Protocol
	switch {
	case incompatible:
		registration.Problem = settings.ProblemIncompatible
	case len(outdated(s.nodes.Tools(), body.Tools)) > 0:
		registration.Problem = settings.ProblemOlderTools
	}
	node, err := s.auth.Settings.RegisterNode(r.Context(), s.wall, registration)
	if errors.Is(err, settings.ErrBuiltinNode) {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "this is the instance's own id")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.nodes.Reschedule()
	if incompatible {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Incompatible",
			fmt.Sprintf("the node speaks protocol %d, this instance %d", body.Protocol, nodes.Protocol))
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.NodeRegistered{NodeId: node.ID, State: gen.NodeRegisteredState(node.State)})
}

// NodeHardware is what is kept of a node's machine.
type NodeHardware struct {
	Encoders      []gen.NodeEncoder `json:"encoders"`
	Cores         int               `json:"cores,omitempty"`
	EncodeEngines int               `json:"encode_engines,omitempty"`
}

// ParseNodeHardware reads what is kept; a node that said nothing has nothing.
func ParseNodeHardware(stored string) NodeHardware {
	var hardware NodeHardware
	if err := json.Unmarshal([]byte(stored), &hardware); err != nil {
		return NodeHardware{}
	}
	return hardware
}

// GPUPlaces is how many conversions the graphics hardware encodes at once; a working encoder whose engines are not known counts as one.
func (h NodeHardware) GPUPlaces() int {
	if !slices.ContainsFunc(h.Encoders, func(one gen.NodeEncoder) bool { return one.Engine != string(transcode.Software) }) {
		return 0
	}
	return max(1, h.EncodeEngines)
}

// Lanes are the node's conversion limits: what a person set, and for the rest what its hardware allows. A machine
// without a hardware encoder has no place for one, whatever was set.
func (h NodeHardware) Lanes(manual map[string]int) map[string]int {
	auto, _ := settings.AutoLaneLimits(settings.LaneHardware{Cores: h.Cores, EncodeEngines: h.GPUPlaces()})
	lanes := map[string]int{"cpu": int(auto.CPU), "gpu": int(auto.GPU), "audio": int(auto.Audio)}
	for lane, limit := range manual {
		if lane != "gpu" || h.GPUPlaces() > 0 {
			lanes[lane] = limit
		}
	}
	return lanes
}

// Engines names each engine once.
func (h NodeHardware) Engines() []string {
	engines := []string{}
	for _, one := range h.Encoders {
		if !slices.Contains(engines, one.Engine) {
			engines = append(engines, one.Engine)
		}
	}
	return engines
}

func (s *Server) rootWritable(root settings.RootFolder) bool {
	return root.Writable && !root.ReadOnly && !s.nodes.ReadOnly()
}

// ListNodeRoots gives a node the root folders and files to know them by.
func (s *Server) ListNodeRoots(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.nodeCaller(w, r); !ok {
		return
	}
	out := []gen.NodeRoot{}
	for _, root := range s.auth.Settings.Snapshot().RootFolders() {
		samples, err := s.nodes.Samples(r.Context(), root.ID)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		view := gen.NodeRoot{RootFolderId: root.ID, Path: root.Path, Writable: s.rootWritable(root), Samples: []gen.NodeSample{}}
		if s.nodes.Prove != nil {
			view.Proof = proofView(s.nodes.Prove(root))
		}
		for _, sample := range samples {
			view.Samples = append(view.Samples, gen.NodeSample{RelPath: sample.RelPath, SizeBytes: sample.SizeBytes, QuickHash: sample.QuickHash})
		}
		out = append(out, view)
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

func proofView(proof *pathmatch.Proof) *gen.SameFolderProof {
	if proof == nil {
		return nil
	}
	return &gen.SameFolderProof{Name: proof.Name, Content: proof.Content}
}

// ReportNodePaths stores where a node found the root folders.
func (s *Server) ReportNodePaths(w http.ResponseWriter, r *http.Request) {
	key, ok := s.nodeCaller(w, r)
	if !ok {
		return
	}
	var body gen.NodeFindings
	if !s.decodeBody(w, r, maxNodeBody, &body, "expected the folders found") {
		return
	}
	node, ok := s.knownNode(w, body.InstanceId, key)
	if !ok {
		return
	}
	// A node nobody approved has told nothing yet that is worth keeping beyond where the folders are.
	var found []settings.NodePath
	roots := s.auth.Settings.Snapshot().RootFolders()
	for _, finding := range body.Findings {
		if !slices.ContainsFunc(roots, func(root settings.RootFolder) bool { return root.ID == finding.RootFolderId }) {
			continue
		}
		source := settings.PathDetected
		if finding.Manual {
			source = settings.PathByHand
		}
		found = append(found, settings.NodePath{
			RootFolderID: finding.RootFolderId, Path: finding.Path, Source: source, State: settings.NodePathState(finding.State),
			Writable: finding.Writable && (finding.Manual || finding.Verified), Verified: finding.Verified, Local: finding.Local,
		})
	}
	if err := s.auth.Settings.SaveDetectedPaths(r.Context(), s.wall, node.ID, found); err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.nodes.Reschedule()
	w.WriteHeader(http.StatusNoContent)
}

// rootsVersion changes when a node should look for the folders again.
func rootsVersion(roots []settings.RootFolder) string {
	lines := make([]string, len(roots))
	for index, root := range roots {
		lines[index] = fmt.Sprintf("%d %s", root.ID, root.Path)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:8])
}

// PollNode answers a node's request for work.
func (s *Server) PollNode(w http.ResponseWriter, r *http.Request) {
	key, ok := s.nodeCaller(w, r)
	if !ok {
		return
	}
	var body gen.NodePoll
	if !s.decodeBody(w, r, maxNodeBody, &body, "expected a poll") {
		return
	}
	node, ok := s.knownNode(w, body.InstanceId, key)
	if !ok {
		return
	}
	report := hub.Poll{TempFree: body.TempFree}
	if body.Free != nil {
		report.Free, report.Capped = *body.Free, true
	}
	for _, held := range body.Running {
		report.Running = append(report.Running, hub.Held{Token: held.Token, ID: held.Id})
	}
	s.keepNodeUsage(node.ID, body.Usage)
	s.clearWriteDeadline(w)
	orders, err := s.nodes.Hub.Poll(r.Context(), node.ID, report, node.State == settings.NodeEnabled)
	if err != nil {
		// The node hung up.
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.nodeOrders(node.ID, orders))
}

func (s *Server) nodeOrders(id int64, orders hub.Orders) gen.NodeOrders {
	snapshot := s.auth.Settings.Snapshot()
	node, _ := snapshot.NodeByID(id)
	roots := snapshot.RootFolders()
	view := gen.NodeOrders{
		State: gen.NodeOrdersState(node.State), Errands: []gen.NodeErrand{}, Cancel: orders.Cancel, Detect: orders.Detect,
		Mappings: []gen.NodeMapping{}, Verify: []gen.NodeMapping{}, Watch: []int64{}, RootsVersion: rootsVersion(roots),
		OfflineGraceSeconds: int(snapshot.NodeOfflineGrace() / time.Second),
	}
	if view.Cancel == nil {
		view.Cancel = []string{}
	}
	for _, errand := range orders.Errands {
		view.Errands = append(view.Errands, gen.NodeErrand{
			Token: errand.Token, Id: errand.ID, Kind: string(errand.Kind), Group: string(errand.Group), Payload: string(errand.Payload),
		})
	}
	watches := node.State == settings.NodeEnabled && !node.Paused && node.Groups[string(nodes.GroupScan)]
	for _, one := range snapshot.NodePaths(id) {
		at := slices.IndexFunc(roots, func(root settings.RootFolder) bool { return root.ID == one.RootFolderID })
		if at < 0 || one.State == settings.PathDisabled {
			continue
		}
		mapping := gen.NodeMapping{RootFolderId: one.RootFolderID, Path: one.Path, Writable: one.Writable && s.rootWritable(roots[at])}
		if one.Source == settings.PathByHand {
			mapping.Writable = s.rootWritable(roots[at])
			view.Verify = append(view.Verify, mapping)
			mapping.Writable = one.Writable && mapping.Writable
		}
		if one.State != settings.PathMapped {
			continue
		}
		view.Mappings = append(view.Mappings, mapping)
		if watches {
			view.Watch = append(view.Watch, one.RootFolderID)
		}
	}
	return view
}

// ReportNodeChanges rescans the folders a node saw change.
func (s *Server) ReportNodeChanges(w http.ResponseWriter, r *http.Request) {
	key, ok := s.nodeCaller(w, r)
	if !ok {
		return
	}
	var body gen.NodeChanges
	if !s.decodeBody(w, r, maxNodeBody, &body, "expected changed folders") {
		return
	}
	node, ok := s.knownNode(w, body.InstanceId, key)
	if !ok {
		return
	}
	roots := s.auth.Settings.Snapshot().RootFolders()
	known := slices.ContainsFunc(roots, func(root settings.RootFolder) bool { return root.ID == body.RootFolderId })
	outside := slices.ContainsFunc(body.Directories, func(dir string) bool {
		return dir == ".." || strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, "../") || strings.Contains(dir, "/../")
	})
	if node.State != settings.NodeEnabled || !known || outside {
		s.badRequest(w, "not folders of a root folder this node watches")
		return
	}
	full := body.Full || len(body.Directories) > maxNodeChanges
	if full {
		body.Directories = nil
	}
	if err := s.nodes.Changed(r.Context(), body.RootFolderId, body.Directories, full); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// errandCaller admits the key of the node that holds the token.
func (s *Server) errandCaller(w http.ResponseWriter, r *http.Request, token string) bool {
	key, ok := s.nodeCaller(w, r)
	if !ok {
		return false
	}
	owner, err := s.nodes.Hub.Owner(token)
	node, found := s.auth.Settings.Snapshot().NodeByID(owner)
	if (err == nil || errors.Is(err, hub.ErrNotYet)) && (!found || node.KeyID != key || node.State != settings.NodeEnabled) {
		err = hub.ErrStale
	}
	if err != nil {
		s.errandFailed(w, err)
		return false
	}
	return true
}

func (s *Server) errandFailed(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, hub.ErrStale):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "this errand is no longer yours")
	case errors.Is(err, hub.ErrNotYet):
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Not yet", "ask again shortly")
	default:
		writeError(w, s.logger, err)
	}
}

// ReportErrandProgress records how far an errand is.
func (s *Server) ReportErrandProgress(w http.ResponseWriter, r *http.Request, token string) {
	if !s.errandCaller(w, r, token) {
		return
	}
	var body gen.NodeProgress
	if !s.decodeBody(w, r, maxNodeBody, &body, "expected done and total") {
		return
	}
	if err := s.nodes.Hub.Progress(token, body.Done, body.Total); err != nil {
		s.errandFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SendErrandPart applies one piece of an errand before it answers.
func (s *Server) SendErrandPart(w http.ResponseWriter, r *http.Request, token string) {
	if !s.errandCaller(w, r, token) {
		return
	}
	var body gen.NodePart
	if !s.decodeBody(w, r, maxNodeBody, &body, "expected a part") {
		return
	}
	// Applying a part can wait on lookups for longer than a response usually may take.
	s.clearWriteDeadline(w)
	if err := s.nodes.Hub.Part(r.Context(), token, body.Seq, runner.Part{Name: body.Name, Data: json.RawMessage(body.Data)}); err != nil {
		s.errandFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SendErrandResult ends an errand.
func (s *Server) SendErrandResult(w http.ResponseWriter, r *http.Request, token string) {
	if !s.errandCaller(w, r, token) {
		return
	}
	var body gen.NodeResult
	if !s.decodeBody(w, r, maxNodeBody, &body, "expected an answer or an error") {
		return
	}
	var answer []byte
	var fault *runner.Fault
	switch {
	case body.Error != nil:
		fault = &runner.Fault{Message: body.Error.Message, Codes: body.Error.Codes}
	case body.Answer != nil:
		answer = []byte(*body.Answer)
	default:
		s.badRequest(w, "an answer or an error is required")
		return
	}
	if err := s.nodes.Hub.Result(token, answer, fault); err != nil {
		s.errandFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetErrandFile sends a file an errand needs.
func (s *Server) GetErrandFile(w http.ResponseWriter, r *http.Request, token, name string) {
	if !s.errandCaller(w, r, token) {
		return
	}
	path, err := s.nodes.Hub.Input(token, name)
	if err != nil {
		s.errandFailed(w, err)
		return
	}
	opened, err := s.fsys.Open(path)
	if err != nil {
		s.notFound(w, "the file is not on disk")
		return
	}
	defer func() { _ = opened.Close() }()
	info, err := s.fsys.Stat(path)
	if err != nil {
		s.notFound(w, "the file is not on disk")
		return
	}
	hash, err := s.nodes.Hub.Hash(path, info.Size)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.sendIdentified(w, r, path, opened, info, hash)
}

// PutErrandFile takes a file an errand produced.
func (s *Server) PutErrandFile(w http.ResponseWriter, r *http.Request, token, name string, params gen.PutErrandFileParams) {
	if !s.errandCaller(w, r, token) {
		return
	}
	var ref nodes.Ref
	if params.RootFolderId != nil && params.RelPath != nil {
		ref = nodes.Ref{Root: *params.RootFolderId, Rel: *params.RelPath}
	}
	// A film takes longer to send than any other body; the node's own connection bounds it.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	s.clearWriteDeadline(w)
	if err := s.nodes.Hub.Store(token, name, ref, r.Body); err != nil {
		s.errandFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sortedKeys keeps what is checked and shown in one order.
func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
