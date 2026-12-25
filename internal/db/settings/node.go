package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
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
		}
		for _, field := range []struct {
			stored string
			into   any
		}{{row.PrioritiesJson, &node.Priorities}, {row.GroupsJson, &node.Groups}, {row.LanesJson, &node.Lanes}} {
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
