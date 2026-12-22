package settings

import (
	"context"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// KeyActivityKeepDays is how long the activity history (event_log) is kept before the daily clean-up.
const KeyActivityKeepDays = "history.activity_keep_days"

// A year of activity answers "when did that arrive" without the log growing for ever.
const (
	DefaultActivityKeepDays = 365
	MinActivityKeepDays     = 7
	MaxActivityKeepDays     = 3650
)

// ActivityKeepDays reads how many days of activity are kept; a value out of range is the default.
func (s *Snapshot) ActivityKeepDays() int {
	days := s.policyInt(KeyActivityKeepDays, DefaultActivityKeepDays)
	if days < MinActivityKeepDays || days > MaxActivityKeepDays {
		return DefaultActivityKeepDays
	}
	return int(days)
}

// SetActivityKeepDays writes the retention, validated on write (ADR-44).
func (c *Cache) SetActivityKeepDays(ctx context.Context, cl clock.Clock, days int64) error {
	if days < MinActivityKeepDays || days > MaxActivityKeepDays {
		return config.Problems{{Path: KeyActivityKeepDays, Value: strconv.FormatInt(days, 10), Expectation: "between 7 and 3650 days"}}
	}
	return c.setPolicies(ctx, cl, map[string]string{KeyActivityKeepDays: strconv.FormatInt(days, 10)})
}
