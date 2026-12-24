package findings

import "time"

// State is where a finding stands.
type State string

// The states.
const (
	Open      State = "open"
	Fixed     State = "fixed"
	Dismissed State = "dismissed"
)

// ResolvedPassed is the resolution of a finding whose subject passes again.
const ResolvedPassed = `{"by":"passed"}`

// FixStarted is the resolution of a finding a fix has taken but not yet reported on.
const FixStarted = `{"by":"fix"}`

// fixRuns is longer than removing one file takes: a fix still unreported after it was cut off.
const fixRuns = time.Hour

// quietAfterFix is how long a fixed finding is not raised again, so a fix that has not taken effect yet is not repeated.
const quietAfterFix = 7 * 24 * time.Hour

// Held is what the store already has about a check and a subject.
type Held struct {
	State      State
	Evidence   string
	ResolvedAt int64
	Resolution string
}

// Change is what an observation does to what is held.
type Change int

const (
	// Keep writes nothing.
	Keep Change = iota
	// Raise inserts a new open finding.
	Raise
	// Refresh updates an open finding's evidence.
	Refresh
	// Reopen opens a fixed or dismissed finding again.
	Reopen
	// Close marks an open finding fixed, because its subject passes.
	Close
)

// Next decides it. held is nil when nothing is held.
func Next(held *Held, failing bool, evidence string, now int64) Change {
	switch {
	case held == nil && failing:
		return Raise
	case held == nil:
		return Keep
	case !failing && held.State == Open:
		return Close
	case !failing:
		return Keep
	case held.State == Open:
		return Refresh
	case held.State == Fixed && held.Resolution == FixStarted && now-held.ResolvedAt >= int64(fixRuns/time.Second):
		return Reopen
	case held.State == Fixed && now-held.ResolvedAt < int64(quietAfterFix/time.Second):
		return Keep
	case held.State == Dismissed && held.Evidence == evidence:
		return Keep
	default:
		return Reopen
	}
}
