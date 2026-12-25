package nodes

import (
	"cmp"
	"slices"
)

// RootAccess is what a node can do with one root folder.
type RootAccess struct {
	Mapped   bool
	Writable bool
	// Local is a folder on the node's own disks, preferred over a network mount at equal priority.
	Local bool
}

// Running is one errand a node holds.
type Running struct {
	ID    string
	Kind  Kind
	Group Group
	Lane  string
	// Work is the errand's call, for the screens.
	Work any
}

// NodeState is what the broker knows of one node.
type NodeState struct {
	ID       int64
	Priority int
	// Priorities overrides Priority for the groups it names.
	Priorities map[Group]int
	Enabled    bool
	Paused     bool
	Online     bool
	// Builtin is this instance: it has every root folder.
	Builtin bool
	Groups  map[Group]bool
	// MaxParallel bounds the errands of every group but transcode together; zero is no bound of its own.
	MaxParallel int
	// Lanes bounds the transcodes per lane; a lane that is not named takes none, except on the built-in node.
	Lanes map[string]int
	// Ceilings, when set, makes each lane's limit cover that lane and every earlier one, as the transcode settings do.
	Ceilings []string
	// Cap bounds every errand of the node together, set by the node itself; Capped says it is in force.
	Cap           int
	Capped        bool
	Running       []Running
	Roots         map[int64]RootAccess
	AllowTransfer bool
	TempFreeBytes int64
}

// Assignment sends the waiting errand at Errand to a node.
type Assignment struct {
	Errand   int
	Node     int64
	Lane     string
	Transfer bool
}

// PriorityFor is the node's priority for a group.
func (n NodeState) PriorityFor(group Group) int {
	if priority, found := n.Priorities[group]; found {
		return priority
	}
	return n.Priority
}

func (n NodeState) access(root int64) RootAccess {
	if n.Builtin {
		return RootAccess{Mapped: true, Writable: true, Local: true}
	}
	return n.Roots[root]
}

// could says whether the node takes the errand at all, leaving aside whether it is free or here now.
func could(node NodeState, errand Errand) (transfer, ok bool) {
	if !node.Enabled || !node.Groups[errand.Group] || slices.Contains(errand.refused, node.ID) {
		return false, false
	}
	if errand.place == BuiltinOnly && !node.Builtin {
		return false, false
	}
	// Work meant for other nodes is handed back when none is here, rather than waiting while this machine could do it.
	if errand.place == RemoteOnly && (node.Builtin || node.Paused || !node.Online) {
		return false, false
	}
	if _, ok := laneOn(node, errand); !ok {
		return false, false
	}
	access := node.access(errand.Root)
	from := errand.Also == 0 || node.access(errand.Also).Mapped
	if access.Mapped && from && (!errand.NeedsWrite || access.Writable) {
		return false, true
	}
	if errand.Transferable && node.AllowTransfer {
		return true, true
	}
	return false, false
}

// laneOn is the lane the errand would take on the node: the best one its hardware offers that has any places at all.
func laneOn(node NodeState, errand Errand) (string, bool) {
	if errand.LanesOn == nil {
		return errand.Lane, true
	}
	lanes := errand.LanesOn(node.ID)
	for _, lane := range lanes {
		if len(node.Ceilings) > 0 {
			if Room(node.Ceilings, node.Lanes, nil, lane) > 0 {
				return lane, true
			}
			continue
		}
		if limit, named := node.Lanes[lane]; limit > 0 || (!named && node.Builtin) {
			return lane, true
		}
	}
	// This machine's limits drop to nothing while somebody watches, which is a wait and not a refusal.
	if node.Builtin && len(lanes) > 0 {
		return lanes[0], true
	}
	return "", false
}

func free(node NodeState, errand Errand) bool {
	// A sweep waits for the reads of what it finds, so it takes no slot: with one slot they would wait for each other.
	if errand.Kind == KindScanSweep {
		return true
	}
	used := map[string]int{}
	others, all := 0, 0
	for _, one := range node.Running {
		switch {
		case one.Kind == KindScanSweep:
			continue
		case one.Group == GroupTranscode:
			used[one.Lane]++
		default:
			others++
		}
		all++
	}
	if node.Capped && all >= node.Cap {
		return false
	}
	if errand.Group != GroupTranscode {
		return node.MaxParallel <= 0 || others < node.MaxParallel
	}
	if len(node.Ceilings) > 0 {
		return Room(node.Ceilings, node.Lanes, used, errand.Lane) > 0
	}
	limit, named := node.Lanes[errand.Lane]
	if !named {
		// The built-in node's lanes are held by the transcoder's own slots.
		return node.Builtin
	}
	return used[errand.Lane] < limit
}

// Room is how many more conversions of the lane fit where each lane's limit covers it and every earlier lane of order;
// a lane with no limit anywhere at or after it has none.
func Room(order []string, limits, used map[string]int, lane string) int {
	room, within, started, bounded := 0, 0, false, false
	for _, tier := range order {
		within += used[tier]
		if tier == lane {
			started = true
		}
		if !started {
			continue
		}
		limit, set := limits[tier]
		if !set {
			continue
		}
		if left := limit - within; !bounded || left < room {
			room, bounded = left, true
		}
	}
	return max(0, room)
}

// Assign sends each waiting errand to the best node free to take it; errands of higher priority choose first, then the earlier.
func Assign(waiting []Errand, nodes []NodeState) []Assignment {
	order := make([]int, len(waiting))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(waiting[b].Priority, waiting[a].Priority) })

	held := slices.Clone(nodes)
	for index := range held {
		held[index].Running = slices.Clone(held[index].Running)
	}
	var assigned []Assignment
	for _, at := range order {
		errand := waiting[at]
		best, bestTransfer := -1, false
		for index := range held {
			node := held[index]
			transfer, ok := could(node, errand)
			errand.Lane, _ = laneOn(node, waiting[at])
			if !ok || node.Paused || !node.Online || (transfer && node.TempFreeBytes < 2*errand.SizeBytes) || !free(node, errand) {
				continue
			}
			if best < 0 || better(errand, node, transfer, held[best], bestTransfer) {
				best, bestTransfer = index, transfer
			}
		}
		if best < 0 {
			continue
		}
		lane, _ := laneOn(held[best], waiting[at])
		held[best].Running = append(held[best].Running, Running{ID: errand.ID, Kind: errand.Kind, Group: errand.Group, Lane: lane})
		assigned = append(assigned, Assignment{Errand: at, Node: held[best].ID, Lane: lane, Transfer: bestTransfer})
	}
	return assigned
}

// better ranks two nodes for one errand: priority, the preferred node, the folder before a transfer, a local disk, the least busy, the id.
func better(errand Errand, a NodeState, aTransfer bool, b NodeState, bTransfer bool) bool {
	truth := func(value bool) int {
		if value {
			return 1
		}
		return 0
	}
	return cmp.Or(
		cmp.Compare(a.PriorityFor(errand.Group), b.PriorityFor(errand.Group)),
		cmp.Compare(truth(errand.PreferNode == a.ID), truth(errand.PreferNode == b.ID)),
		cmp.Compare(truth(bTransfer), truth(aTransfer)),
		cmp.Compare(truth(a.access(errand.Root).Local), truth(b.access(errand.Root).Local)),
		cmp.Compare(len(b.Running), len(a.Running)),
		cmp.Compare(b.ID, a.ID),
	) > 0
}
