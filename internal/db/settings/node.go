package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// KeyInstanceID is this installation's identity towards nodes and peers, made at first start and never changed.
const KeyInstanceID = "instance.id"

// KeyInstanceName is the name other instances show for this one; empty is the host's name.
const KeyInstanceName = "instance.name"

// NodeStatus is whether a node may be given work.
type NodeStatus string

// The states of a node.
const (
	NodePending  NodeStatus = "pending"
	NodeEnabled  NodeStatus = "enabled"
	NodeDisabled NodeStatus = "disabled"
)

// Node is a machine that takes delegable work.
type Node struct {
	ID         int64
	InstanceID string
	Name       string
	Builtin    bool
	State      NodeStatus
	Paused     bool
	Priority   int
	// Priorities overrides Priority per group of work.
	Priorities map[string]int
	// MaxParallel bounds everything but transcodes; zero is no bound of its own.
	MaxParallel   int
	Groups        map[string]bool
	Lanes         map[string]int
	AllowTransfer bool
	Version       string
	Hardware      string
	LastSeenAt    time.Time
	CreatedAt     time.Time
	// KeyID is the API key the node is approved with; another one makes it pending again.
	KeyID   int64
	Problem NodeProblem
	// Tools is the version of each tool by the group of work it answers.
	Tools map[string]string
}

// NodeProblem is why a node is held back.
type NodeProblem string

// The problems.
const (
	ProblemNewKey       NodeProblem = "new_key"
	ProblemIncompatible NodeProblem = "incompatible"
	ProblemOlderTools   NodeProblem = "older_tools"
)

// The waits of the node protocol.
const (
	KeyNodePollWait     = "nodes.poll_wait_seconds"
	KeyNodeUnreachable  = "nodes.unreachable_seconds"
	KeyNodeOfflineGrace = "nodes.offline_grace_seconds"

	DefaultNodePollWait     = 25
	DefaultNodeUnreachable  = 45
	DefaultNodeOfflineGrace = 180
)

// NodePollWait is how long a node's poll waits for work; it stays under the server's write timeout.
func (s *Snapshot) NodePollWait() time.Duration {
	return time.Duration(min(max(s.policyInt(KeyNodePollWait, DefaultNodePollWait), 1), 50)) * time.Second
}

// NodeUnreachable is how long without contact before a node gets nothing new.
func (s *Snapshot) NodeUnreachable() time.Duration {
	return time.Duration(min(max(s.policyInt(KeyNodeUnreachable, DefaultNodeUnreachable), 10), 3600)) * time.Second
}

// NodeOfflineGrace is how long without contact before a node's work goes elsewhere.
func (s *Snapshot) NodeOfflineGrace() time.Duration {
	return max(time.Duration(min(max(s.policyInt(KeyNodeOfflineGrace, DefaultNodeOfflineGrace), 30), 86400))*time.Second, s.NodeUnreachable())
}

// What a node does until an administrator says otherwise: the groups that change no library file.
const (
	NewNodePriority    = 10
	NewNodeMaxParallel = 1
)

// NodeGroupsOn are the groups a newly approved node takes.
var NodeGroupsOn = map[string]bool{"scan": true, "probe": true, "pictures": true, "fingerprint": true}

// NodePathSource is who said where a root folder is.
type NodePathSource string

// The sources.
const (
	PathDetected NodePathSource = "auto"
	PathByHand   NodePathSource = "manual"
)

// NodePathState is whether a node can reach a root folder.
type NodePathState string

// The states; missing was looked for and not found, unknown had nothing to look for.
const (
	PathMapped   NodePathState = "mapped"
	PathMissing  NodePathState = "missing"
	PathUnknown  NodePathState = "unknown"
	PathDisabled NodePathState = "disabled"
)

// NodePath is where one root folder is on one node.
type NodePath struct {
	NodeID, RootFolderID int64
	Path                 string
	Source               NodePathSource
	State                NodePathState
	Writable             bool
	// Verified says the known files were seen there.
	Verified bool
	// Local is a disk of the node's own rather than a share.
	Local     bool
	CheckedAt time.Time
}

// NodeByID finds one node.
func (s *Snapshot) NodeByID(id int64) (Node, bool) {
	for _, node := range s.nodes {
		if node.ID == id {
			return node, true
		}
	}
	return Node{}, false
}

// NodePaths are the folders of one node.
func (s *Snapshot) NodePaths(node int64) []NodePath {
	var out []NodePath
	for _, one := range s.nodePaths {
		if one.NodeID == node {
			out = append(out, one)
		}
	}
	return out
}

// InstanceID is this installation's identity; empty before the first start finished.
func (s *Snapshot) InstanceID() string { return s.policy[KeyInstanceID] }

// InstanceName is the name a person gave this instance; empty when none.
func (s *Snapshot) InstanceName() string { return s.policy[KeyInstanceName] }

// Nodes are the machines that take work, the built-in one first.
func (s *Snapshot) Nodes() []Node { return s.nodes }

// SetInstanceName stores the name; empty goes back to the host's.
func (c *Cache) SetInstanceName(ctx context.Context, cl clock.Clock, name string) error {
	return c.setPolicies(ctx, cl, map[string]string{KeyInstanceName: name})
}

// EnsureIdentity gives the instance its id, keeping one it has, and the built-in node its row.
func (c *Cache) EnsureIdentity(ctx context.Context, cl clock.Clock, newID string, groups []string) error {
	id := c.Snapshot().InstanceID()
	if id == "" {
		id = newID
		if err := c.setPolicies(ctx, cl, map[string]string{KeyInstanceID: id}); err != nil {
			return fmt.Errorf("settings: store the instance id: %w", err)
		}
	}
	for _, node := range c.Snapshot().Nodes() {
		if node.Builtin {
			return nil
		}
	}
	on := make(map[string]bool, len(groups))
	for _, group := range groups {
		on[group] = true
	}
	encoded, err := json.Marshal(on)
	if err != nil {
		return err
	}
	err = c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.InsertBuiltinNode(ctx, settingsdb.InsertBuiltinNodeParams{
			InstanceID: id, Name: "This instance", GroupsJson: string(encoded), CreatedAt: cl.Now().Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("settings: add the built-in node: %w", err)
	}
	return nil
}

func convertNodes(rows []settingsdb.Node) ([]Node, error) {
	nodes := make([]Node, 0, len(rows))
	for _, row := range rows {
		node := Node{
			ID: row.ID, InstanceID: row.InstanceID, Name: row.Name, Builtin: row.Builtin != 0, State: NodeStatus(row.State),
			Paused: row.Paused != 0, Priority: int(row.Priority), MaxParallel: int(row.MaxParallel),
			AllowTransfer: row.AllowTransfer != 0, Version: row.Version.String, Hardware: row.HardwareJson.String,
			LastSeenAt: unixOrZero(row.LastSeenAt), CreatedAt: time.Unix(row.CreatedAt, 0).UTC(),
			KeyID: row.KeyID.Int64, Problem: NodeProblem(row.Problem.String),
		}
		for _, field := range []struct {
			stored string
			into   any
		}{{row.PrioritiesJson, &node.Priorities}, {row.GroupsJson, &node.Groups}, {row.LanesJson, &node.Lanes}, {row.ToolsJson, &node.Tools}} {
			if err := json.Unmarshal([]byte(field.stored), field.into); err != nil {
				return nil, fmt.Errorf("settings: node %q: %w", row.Name, err)
			}
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// KeyAcceptChanges is whether other instances may change this one; off makes it serve only.
const KeyAcceptChanges = "federation.accept_changes"

// SetAcceptChanges makes the instance read-only towards paired ones, or no longer.
func (c *Cache) SetAcceptChanges(ctx context.Context, cl clock.Clock, accept bool) error {
	return c.setPolicies(ctx, cl, map[string]string{KeyAcceptChanges: strconv.FormatBool(accept)})
}

// AcceptChanges is on unless switched off.
func (s *Snapshot) AcceptChanges() bool { return s.policyBool(KeyAcceptChanges, true) }

// NodeRegistration is what a node says of itself; an empty Name asks for one.
type NodeRegistration struct {
	InstanceID, Name, Version, Hardware string
	Tools                               map[string]string
	KeyID                               int64
	Problem                             NodeProblem
}

// workerName is what a node without a name of its own is called, with the lowest number free.
func workerName(taken []settingsdb.Node) string {
	for number := 1; ; number++ {
		name := "Worker " + strconv.Itoa(number)
		if !slices.ContainsFunc(taken, func(row settingsdb.Node) bool { return strings.EqualFold(row.Name, name) }) {
			return name
		}
	}
}

// ErrBuiltinNode refuses what only a node of its own machine can have done to it.
var ErrBuiltinNode = errors.New("settings: not for the built-in node")

// RegisterNode adds an unknown node as pending, and notes what a known one says; a known one with another key is pending
// again, since its id alone proves nothing.
func (c *Cache) RegisterNode(ctx context.Context, cl clock.Clock, reg NodeRegistration) (Node, error) {
	tools, err := json.Marshal(cmpMap(reg.Tools))
	if err != nil {
		return Node{}, err
	}
	now := sql.NullInt64{Int64: cl.Now().Unix(), Valid: true}
	version := sql.NullString{String: reg.Version, Valid: reg.Version != ""}
	hardware := sql.NullString{String: reg.Hardware, Valid: reg.Hardware != ""}
	key := sql.NullInt64{Int64: reg.KeyID, Valid: true}
	known, found := c.Snapshot().nodeByInstance(reg.InstanceID)
	switch {
	case found && known.Builtin:
		return Node{}, ErrBuiltinNode
	case !found:
		groups, err := json.Marshal(NodeGroupsOn)
		if err != nil {
			return Node{}, err
		}
		err = c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
			name := reg.Name
			if name == "" {
				taken, err := queries.ListNodes(ctx)
				if err != nil {
					return err
				}
				name = workerName(taken)
			}
			return queries.InsertNode(ctx, settingsdb.InsertNodeParams{
				InstanceID: reg.InstanceID, Name: name, Priority: NewNodePriority, MaxParallel: NewNodeMaxParallel,
				GroupsJson: string(groups), LanesJson: "{}", Version: version, HardwareJson: hardware, LastSeenAt: now,
				CreatedAt: cl.Now().Unix(), KeyID: key, Problem: problem(reg.Problem), ToolsJson: string(tools),
			})
		})
		if err != nil {
			return Node{}, fmt.Errorf("settings: add node %q: %w", reg.Name, err)
		}
	default:
		state, held := known.State, reg.Problem
		if known.KeyID != reg.KeyID {
			state, held = NodePending, ProblemNewKey
		} else if known.State == NodePending && known.Problem == ProblemNewKey {
			held = ProblemNewKey
		}
		// A node that only says the same again is not worth a write each time.
		same := known.Version == reg.Version && known.Hardware == reg.Hardware && maps.Equal(known.Tools, cmpMap(reg.Tools)) &&
			state == known.State && held == known.Problem && known.KeyID == reg.KeyID
		if same {
			return known, nil
		}
		err = c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
			return queries.UpdateNodeRegistration(ctx, settingsdb.UpdateNodeRegistrationParams{
				Version: version, HardwareJson: hardware, ToolsJson: string(tools), KeyID: key, State: string(state),
				Problem: problem(held), LastSeenAt: now, ID: known.ID,
			})
		})
		if err != nil {
			return Node{}, fmt.Errorf("settings: note node %q: %w", reg.Name, err)
		}
	}
	node, found := c.Snapshot().nodeByInstance(reg.InstanceID)
	if !found {
		return Node{}, fmt.Errorf("settings: node %q: %w", reg.Name, ErrNotFound)
	}
	return node, nil
}

func cmpMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func problem(p NodeProblem) sql.NullString { return sql.NullString{String: string(p), Valid: p != ""} }

func (s *Snapshot) nodeByInstance(id string) (Node, bool) {
	for _, node := range s.nodes {
		if node.InstanceID == id {
			return node, true
		}
	}
	return Node{}, false
}

// SaveNode stores what an administrator sets on a node.
func (c *Cache) SaveNode(ctx context.Context, node Node) error {
	encoded := make([]string, 3)
	for index, value := range []any{node.Priorities, node.Groups, node.Lanes} {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		encoded[index] = strings.Replace(string(data), "null", "{}", 1)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateNodeSettings(ctx, settingsdb.UpdateNodeSettingsParams{
			Name: node.Name, Priority: int64(node.Priority), PrioritiesJson: encoded[0], MaxParallel: int64(node.MaxParallel),
			GroupsJson: encoded[1], LanesJson: encoded[2], AllowTransfer: boolToInt(node.AllowTransfer), ID: node.ID,
		})
	})
}

// SetNodeState approves or disables a node.
func (c *Cache) SetNodeState(ctx context.Context, id int64, state NodeStatus) error {
	if node, found := c.Snapshot().NodeByID(id); found && node.Builtin {
		return ErrBuiltinNode
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetNodeState(ctx, settingsdb.SetNodeStateParams{State: string(state), ID: id})
	})
}

// SetNodePaused stops new work going to a node, or lets it again.
func (c *Cache) SetNodePaused(ctx context.Context, id int64, paused bool) error {
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetNodePaused(ctx, settingsdb.SetNodePausedParams{Paused: boolToInt(paused), ID: id})
	})
}

// SetNodeSeen notes when a node was last heard from, on a change of its presence rather than on every call.
func (c *Cache) SetNodeSeen(ctx context.Context, id int64, at time.Time) error {
	return c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetNodeSeen(ctx, settingsdb.SetNodeSeenParams{LastSeenAt: sql.NullInt64{Int64: at.Unix(), Valid: true}, ID: id})
	})
}

// DeleteNode forgets a node and its folders.
func (c *Cache) DeleteNode(ctx context.Context, id int64) error {
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		removed, err := queries.DeleteNode(ctx, id)
		if err == nil && removed == 0 {
			return ErrBuiltinNode
		}
		return err
	})
}

// SaveDetectedPaths stores what a node found; a row set by hand is left as it is.
func (c *Cache) SaveDetectedPaths(ctx context.Context, cl clock.Clock, node int64, found []NodePath) error {
	now := sql.NullInt64{Int64: cl.Now().Unix(), Valid: true}
	return c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		for _, one := range found {
			path := sql.NullString{String: one.Path, Valid: one.Path != ""}
			// A path a person named is only checked, and only while it is still the one named.
			if one.Source == PathByHand {
				if err := queries.CheckManualNodePath(ctx, settingsdb.CheckManualNodePathParams{
					Writable: boolToInt(one.Writable), Verified: boolToInt(one.Verified), Local: boolToInt(one.Local), CheckedAt: now,
					NodeID: node, RootFolderID: one.RootFolderID, Path: path,
				}); err != nil {
					return err
				}
				continue
			}
			if err := queries.SaveDetectedNodePath(ctx, settingsdb.SaveDetectedNodePathParams{
				NodeID: node, RootFolderID: one.RootFolderID, Path: path, State: string(one.State),
				Writable: boolToInt(one.Writable), Verified: boolToInt(one.Verified), Local: boolToInt(one.Local), CheckedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetNodePath names a folder's place on a node by hand, or with disabled keeps the node off it.
func (c *Cache) SetNodePath(ctx context.Context, node, root int64, path string, disabled bool) error {
	state := PathMapped
	if disabled {
		state = PathDisabled
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetManualNodePath(ctx, settingsdb.SetManualNodePathParams{
			NodeID: node, RootFolderID: root, Path: sql.NullString{String: path, Valid: path != ""}, State: string(state),
			// A folder named by hand is tried for writing until the node says otherwise.
			Writable: 1,
		})
	})
}

// ResetNodePath gives a folder back to detection.
func (c *Cache) ResetNodePath(ctx context.Context, node, root int64) error {
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteNodePath(ctx, settingsdb.DeleteNodePathParams{NodeID: node, RootFolderID: root})
	})
}

func convertNodePaths(rows []settingsdb.NodePath) []NodePath {
	out := make([]NodePath, len(rows))
	for index, row := range rows {
		out[index] = NodePath{
			NodeID: row.NodeID, RootFolderID: row.RootFolderID, Path: row.Path.String, Source: NodePathSource(row.Source),
			State: NodePathState(row.State), Writable: row.Writable != 0, Verified: row.Verified != 0, Local: row.Local != 0,
			CheckedAt: unixOrZero(row.CheckedAt),
		}
	}
	return out
}

// SetNodeWaits stores the protocol's three waits, in seconds.
func (c *Cache) SetNodeWaits(ctx context.Context, cl clock.Clock, pollWait, unreachable, offlineGrace int) error {
	return c.setPolicies(ctx, cl, formatInts(map[string]int64{
		KeyNodePollWait: int64(pollWait), KeyNodeUnreachable: int64(unreachable), KeyNodeOfflineGrace: int64(offlineGrace),
	}))
}
