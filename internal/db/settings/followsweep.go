package settings

// KeyFollowSweepBudget is how many follows one sweep reads; the rest wait for the next sweep, oldest-read first.
const KeyFollowSweepBudget = "follow.sweep_budget"

// DefaultFollowSweepBudget keeps one sweep inside the providers' pace on a library with hundreds of follows.
const DefaultFollowSweepBudget = 100

// FollowSweepBudget is the follows one sweep reads; 0 reads every follow.
func (s *Snapshot) FollowSweepBudget() int {
	return int(max(s.policyInt(KeyFollowSweepBudget, DefaultFollowSweepBudget), 0))
}
