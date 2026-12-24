package settings

import (
	"context"
	"encoding/json"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// Keys of the clean-up of Solarr's own download categories.
const (
	KeyOrphanCleanup = "cleanup.orphans"
	KeyOrphanIgnored = "cleanup.orphans_ignored"
)

// OrphanCleanup is whether the scheduled clean-up recycles what nothing claims; off unless turned on.
func (s *Snapshot) OrphanCleanup() bool { return s.policyBool(KeyOrphanCleanup, false) }

// OrphanIgnored are the name pieces, category names and hashes the clean-up leaves alone.
func (s *Snapshot) OrphanIgnored() []string { return s.policyStringList(KeyOrphanIgnored) }

// SetOrphanCleanup stores the switch and the ignore list together.
func (c *Cache) SetOrphanCleanup(ctx context.Context, cl clock.Clock, enabled bool, ignored []string) error {
	encoded, _ := json.Marshal(cleanedList(ignored)) // a list of strings always encodes
	return c.setPolicies(ctx, cl, map[string]string{KeyOrphanCleanup: boolPolicy(enabled), KeyOrphanIgnored: string(encoded)})
}
