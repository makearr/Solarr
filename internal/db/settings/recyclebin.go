package settings

import (
	"context"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// Section 10.8's bounds on the recycle bin: how long an entry stays, and how much each root may give it.
const (
	KeyRecycleBinMaxBytes         = "recycle_bin.max_bytes"
	KeyRecycleBinMaxPercentOfRoot = "recycle_bin.max_percent_of_root"
	KeyRecycleBinMinFreeBytes     = "recycle_bin.min_free_bytes"
	KeyRecycleBinMinFreePercent   = "recycle_bin.min_free_percent"
	KeyRecycleBinMaxAgeDays       = "recycle_bin.max_age_days"
)

// The shipped bounds: a root keeps the larger of 30 GiB and a tenth of itself free by emptying its bin, oldest first;
// nothing caps a bin's size, and an entry goes after 30 days.
const (
	DefaultRecycleBinMinFreeBytes     = 30 << 30
	DefaultRecycleBinMinFreePercent   = 10
	DefaultRecycleBinMaxPercentOfRoot = 0
	DefaultRecycleBinMaxAgeDays       = 30
)

// RecycleBinLimits bounds each root's bin by space and every entry by age. Zero turns a bound off; the oldest entries
// go first once one is exceeded.
type RecycleBinLimits struct {
	// MaxBytes and MaxPercentOfRoot cap one root's bin, in bytes and as a share of the root.
	MaxBytes         int64
	MaxPercentOfRoot int64
	// MinFreeBytes and MinFreePercent empty a root's bin, oldest first, while the root has less free space than the larger.
	MinFreeBytes   int64
	MinFreePercent int64
	// MaxAgeDays is how long an entry stays before it is purged; 0 keeps it until space is needed.
	MaxAgeDays int64
}

// DefaultRecycleBinLimits are the limits of an instance that stored none.
func DefaultRecycleBinLimits() RecycleBinLimits {
	return RecycleBinLimits{
		MaxPercentOfRoot: DefaultRecycleBinMaxPercentOfRoot, MinFreeBytes: DefaultRecycleBinMinFreeBytes,
		MinFreePercent: DefaultRecycleBinMinFreePercent, MaxAgeDays: DefaultRecycleBinMaxAgeDays,
	}
}

// RecycleBinLimits reads the limits, or the defaults for any not stored.
func (s *Snapshot) RecycleBinLimits() RecycleBinLimits {
	defaults := DefaultRecycleBinLimits()
	return RecycleBinLimits{
		MaxBytes:         s.policyInt(KeyRecycleBinMaxBytes, defaults.MaxBytes),
		MaxPercentOfRoot: s.policyInt(KeyRecycleBinMaxPercentOfRoot, defaults.MaxPercentOfRoot),
		MinFreeBytes:     s.policyInt(KeyRecycleBinMinFreeBytes, defaults.MinFreeBytes),
		MinFreePercent:   s.policyInt(KeyRecycleBinMinFreePercent, defaults.MinFreePercent),
		MaxAgeDays:       s.policyInt(KeyRecycleBinMaxAgeDays, defaults.MaxAgeDays),
	}
}

// SetRecycleBinLimits writes the limits, validated on write (ADR-44).
func (c *Cache) SetRecycleBinLimits(ctx context.Context, cl clock.Clock, limits RecycleBinLimits) error {
	if problems := validateRecycleBinLimits(limits); len(problems) > 0 {
		return problems
	}
	return c.setPolicies(ctx, cl, formatInts(map[string]int64{
		KeyRecycleBinMaxBytes: limits.MaxBytes, KeyRecycleBinMaxPercentOfRoot: limits.MaxPercentOfRoot,
		KeyRecycleBinMinFreeBytes: limits.MinFreeBytes, KeyRecycleBinMinFreePercent: limits.MinFreePercent,
		KeyRecycleBinMaxAgeDays: limits.MaxAgeDays,
	}))
}

func validateRecycleBinLimits(limits RecycleBinLimits) config.Problems {
	var problems config.Problems
	if limits.MaxBytes < 0 {
		problems = append(problems, config.Problem{Path: "max_bytes",
			Value: strconv.FormatInt(limits.MaxBytes, 10), Expectation: "0 (no limit) or a number of bytes"})
	}
	if limits.MaxPercentOfRoot < 0 || limits.MaxPercentOfRoot > 100 {
		problems = append(problems, config.Problem{Path: "max_percent_of_root",
			Value: strconv.FormatInt(limits.MaxPercentOfRoot, 10), Expectation: "0 (no limit) to 100 percent"})
	}
	if limits.MinFreeBytes < 0 {
		problems = append(problems, config.Problem{Path: "min_free_bytes",
			Value: strconv.FormatInt(limits.MinFreeBytes, 10), Expectation: "0 (no floor) or a number of bytes"})
	}
	if limits.MinFreePercent < 0 || limits.MinFreePercent > 100 {
		problems = append(problems, config.Problem{Path: "min_free_percent",
			Value: strconv.FormatInt(limits.MinFreePercent, 10), Expectation: "0 (no floor) to 100 percent"})
	}
	if limits.MaxAgeDays < 0 || limits.MaxAgeDays > 3650 {
		problems = append(problems, config.Problem{Path: "max_age_days",
			Value: strconv.FormatInt(limits.MaxAgeDays, 10), Expectation: "0 (keep until space is needed) to 3650 days"})
	}
	return problems
}

// MaxAge is how long a recycled entry stays: the limit in days, or effectively for ever at 0.
func (l RecycleBinLimits) MaxAge() time.Duration {
	if l.MaxAgeDays <= 0 {
		return 100 * 365 * 24 * time.Hour
	}
	return time.Duration(l.MaxAgeDays) * 24 * time.Hour
}
