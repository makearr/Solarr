package settings

import (
	"context"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// KeyFollowSweepBudget is how many follows one sweep reads; the rest wait for the next sweep, oldest-read first.
const KeyFollowSweepBudget = "follow.sweep_budget"

// DefaultFollowSweepBudget keeps one sweep inside the providers' pace on a library with hundreds of follows.
const DefaultFollowSweepBudget = 100

// FollowSweepBudget is the follows one sweep reads; 0 reads every follow.
func (s *Snapshot) FollowSweepBudget() int {
	return int(max(s.policyInt(KeyFollowSweepBudget, DefaultFollowSweepBudget), 0))
}

// MaxFollowSweepBudget bounds the budget a person may state.
const MaxFollowSweepBudget = 10000

// SetFollowSweepBudget writes the budget, validated on write (ADR-44); 0 reads every follow.
func (c *Cache) SetFollowSweepBudget(ctx context.Context, cl clock.Clock, budget int64) error {
	if budget < 0 || budget > MaxFollowSweepBudget {
		return config.Problems{{Path: KeyFollowSweepBudget, Value: strconv.FormatInt(budget, 10), Expectation: "0 to " + strconv.Itoa(MaxFollowSweepBudget)}}
	}
	return c.setPolicies(ctx, cl, map[string]string{KeyFollowSweepBudget: strconv.FormatInt(budget, 10)})
}
