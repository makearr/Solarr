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
)

// Local is what this instance has of a peer's work.
type Local struct {
	// Held is the works of the library that any of the peer's ids name.
	Held []int64
	// Seen says the work was synced before; Declined that a person here removed it since.
	Seen, Declined bool
	HasIDs         bool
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
	case local.Seen || local.Declined:
		return SyncDeclined
	}
	return SyncAdd
}
