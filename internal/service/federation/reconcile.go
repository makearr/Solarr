package federation

import (
	"slices"

	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// SyncAction is what a pass does with one of a peer's works.
type SyncAction string

// The actions.
const (
	SyncAdd       SyncAction = "add"
	SyncUpdate    SyncAction = "update"
	SyncDeclined  SyncAction = "declined"
	SyncAmbiguous SyncAction = "ambiguous"
	SyncNoIDs     SyncAction = "no_ids"
	// SyncElsewhere takes the values over for a work another library holds, without adding it to this one.
	SyncElsewhere SyncAction = "elsewhere"
)

// Local is what this instance has of a peer's work.
type Local struct {
	// Held is the works of the library that any of the peer's ids name.
	Held []int64
	// Elsewhere is such works of other libraries only; Copy says the pair brings every file, so this library is filled too.
	Elsewhere []int64
	Copy      bool
	// Seen says the work was synced before; Declined that it was found removed; Removed that a person took it out of
	// this library.
	Seen, Declined, Removed bool
	HasIDs                  bool
}

// PlanWork decides what to do with one work. A work synced before and gone from the library was removed here, by a
// person or otherwise, and is not brought back; adding it again here ends that.
func PlanWork(local Local) SyncAction {
	switch {
	case !local.HasIDs:
		return SyncNoIDs
	case len(local.Held) > 1:
		return SyncAmbiguous
	case len(local.Held) == 1:
		return SyncUpdate
	case local.Removed:
		return SyncDeclined
	case len(local.Elsewhere) > 1:
		return SyncAmbiguous
	// A work another library holds was not removed, whatever an earlier pass of another pair remembers.
	case len(local.Elsewhere) == 1 && local.Copy:
		return SyncAdd
	case len(local.Elsewhere) == 1:
		return SyncElsewhere
	case local.Seen || local.Declined:
		return SyncDeclined
	}
	return SyncAdd
}

// PlanParts is which of this instance's parts to switch for a peer's: on for those it switched on since lastOff, or
// monitors when first seen; off only where the work was just added. nowOff is what to remember of the peer.
func PlanParts(theirs, ours []instancelink.Part, lastOff []string, added bool) (on, off []int64, nowOff []string) {
	byRef := map[string]instancelink.Part{}
	byID := map[string][]instancelink.Part{}
	for _, part := range ours {
		byRef[part.Ref] = part
		for provider, id := range part.ExternalIDs {
			key := provider + "\x1f" + id
			byID[key] = append(byID[key], part)
		}
	}
	// An id that names several parts says nothing of which; the place in the work does.
	find := func(their instancelink.Part) (instancelink.Part, bool) {
		for provider, id := range their.ExternalIDs {
			if found := byID[provider+"\x1f"+id]; len(found) == 1 {
				return found[0], true
			}
		}
		part, found := byRef[their.Ref]
		return part, found
	}
	nowOff = []string{}
	for _, their := range theirs {
		if !their.Monitored {
			nowOff = append(nowOff, their.Ref)
		}
		part, found := find(their)
		if !found {
			continue
		}
		turnedOn := their.Monitored && (lastOff == nil || slices.Contains(lastOff, their.Ref))
		switch {
		case added && !their.Monitored && part.Monitored:
			off = append(off, part.ID)
		case !added && turnedOn && !part.Monitored:
			on = append(on, part.ID)
		}
	}
	return on, off, nowOff
}
