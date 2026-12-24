// Package model holds the pure domain types shared across media types: no I/O, no
// database tags, no plugin imports (architecture.md section 6). It exists so a type
// that must mean the same thing for music, TV and a ROM has exactly one definition.
package model

// EvidenceExactTitleYear marks a candidate whose normalised title and year are the unit's own: a held unit offers it as one-click Confirm.
const EvidenceExactTitleYear = "exact_title_year"

// MatchEvidence is why a Match or Identification was made -- data, never a formatted
// string (ADR-10), so F1's "why?" can render it directly and a translation never has
// to touch matching logic.
type MatchEvidence struct {
	Kind   string // "external_id" | "embedded_tag" | "hash" | "fingerprint" | "parse" | "provenance"
	Detail string // "MUSICBRAINZ_TRACKID=abc-123" -- human-readable, not user input
}

// EvidencePartChoice marks a candidate that names the parts a file would be, one of several readings a person picks from.
const EvidencePartChoice = "part_choice"

// ItemState is what the planner, hunt queue, UI and discovery all plan against.
// PARTIAL is first-class everywhere, not a music special case: a TV season uses it too.
type ItemState string

const (
	// ItemStateMissing means Present is zero.
	ItemStateMissing ItemState = "MISSING"
	// ItemStatePartial means some but not all of a SET is present.
	ItemStatePartial ItemState = "PARTIAL"
	// ItemStateComplete means everything required is present.
	ItemStateComplete ItemState = "COMPLETE"
	// ItemStateUpgradable means complete, but a better version is being sought.
	ItemStateUpgradable ItemState = "UPGRADABLE"
)
