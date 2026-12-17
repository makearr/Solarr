package settings

import (
	"context"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// PoolSizeLimit is the most workers one pool may be given.
const PoolSizeLimit = 32

// PoolSizeDef is one job pool whose worker count a person may change.
type PoolSizeDef struct {
	// Pool is the jobs pool's name; Key is the setting that holds its size; Default is what the pool has until one is chosen.
	Pool, Key string
	Default   int
}

// PoolSizeDefs are the pools whose sizes are settings; the import, rescan, move and maintenance pools are one worker by design.
var PoolSizeDefs = []PoolSizeDef{
	{"search", "scheduler.pool.search", 4}, {"acquire", "scheduler.pool.acquire", 2}, {"metadata", "scheduler.pool.metadata", 4},
	{"scan", "scheduler.pool.scan", 4}, {"files", "scheduler.pool.files", 2}, {"housekeeping", "scheduler.pool.housekeeping", 2},
}

func registerPoolSizes(registry *Registry) {
	for _, def := range PoolSizeDefs {
		registry.MustRegister(SettingDef{
			Key: def.Key, Kind: KindInt, Tier: TierExpert, Name: "Workers of the " + def.Pool + " pool",
			HelpText: "How many jobs of this pool run at once, 1 to 32. Applies after a restart.", Default: strconv.Itoa(def.Default),
		})
	}
}

// PoolSize is the worker count stored for a pool, or its default.
func (s *Snapshot) PoolSize(pool string) int {
	for _, def := range PoolSizeDefs {
		if def.Pool == pool {
			size := int(s.policyInt(def.Key, int64(def.Default)))
			if size < 1 || size > PoolSizeLimit {
				return def.Default
			}
			return size
		}
	}
	return 1
}

// PoolSizeStored says a person chose the pool's size.
func (s *Snapshot) PoolSizeStored(pool string) bool {
	for _, def := range PoolSizeDefs {
		if def.Pool == pool {
			_, found := s.policy[def.Key]
			return found
		}
	}
	return false
}

// SetPoolSize stores a pool's worker count, validated on write.
func (c *Cache) SetPoolSize(ctx context.Context, cl clock.Clock, pool string, size int) error {
	for _, def := range PoolSizeDefs {
		if def.Pool != pool {
			continue
		}
		if size < 1 || size > PoolSizeLimit {
			return config.Problems{{Path: def.Key, Value: strconv.Itoa(size), Expectation: "1 to " + strconv.Itoa(PoolSizeLimit)}}
		}
		return c.setPolicies(ctx, cl, map[string]string{def.Key: strconv.Itoa(size)})
	}
	return config.Problems{{Path: "pool", Value: pool, Expectation: "one of the sized pools"}}
}
