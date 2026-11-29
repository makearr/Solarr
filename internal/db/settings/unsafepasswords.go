package settings

import (
	"context"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// KeyAllowUnsafePasswords lets accounts use any non-empty password instead of one of the minimum length.
const KeyAllowUnsafePasswords = "auth.allow_unsafe_passwords"

// AllowUnsafePasswords is whether a new password may be shorter than the minimum; off by default.
func (s *Snapshot) AllowUnsafePasswords() bool { return s.policyBool(KeyAllowUnsafePasswords, false) }

// SetAllowUnsafePasswords changes the rule for new passwords only; existing ones are never re-checked.
func (c *Cache) SetAllowUnsafePasswords(ctx context.Context, cl clock.Clock, allowed bool) error {
	return c.setPolicies(ctx, cl, map[string]string{KeyAllowUnsafePasswords: boolPolicy(allowed)})
}
