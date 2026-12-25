package federation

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
