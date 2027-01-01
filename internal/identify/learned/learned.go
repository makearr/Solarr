// Package learned turns what a person corrected into keys a later name is looked up by (plan/03, ADR-45).
package learned

import "errors"

// Kind is how far a rule reaches.
type Kind string

// The kinds: an exact name, the name without its episode, issue or quality, and a provider a library prefers.
const (
	KindName     Kind = "name"
	KindPattern  Kind = "pattern"
	KindProvider Kind = "provider"
	// KindNumbering is how one group numbers one series, and KindAlias another name of a work's artist or author.
	KindNumbering Kind = "numbering"
	KindAlias     Kind = "alias"
)

// Origin is where a person said it.
type Origin string

// The places a person corrects a match, and a confirmed suggestion.
const (
	OriginReview     Origin = "review"
	OriginImport     Origin = "import"
	OriginRematch    Origin = "rematch"
	OriginUnmatch    Origin = "unmatch"
	OriginSearch     Origin = "search"
	OriginSuggestion Origin = "suggestion"
)

// State is whether a rule applies.
type State string

// A suggested rule waits for a person; a refused one is remembered so that it is not suggested again.
const (
	StateActive    State = "active"
	StateSuggested State = "suggested"
	StateRefused   State = "refused"
)

// ErrNoRule is a rule that is not there, or not in the state the action needs.
var ErrNoRule = errors.New("learned: no such rule")

// Filter narrows a list of rules; the zero value is every one.
type Filter struct {
	State      State
	CategoryID int64
	// Words are looked for in the name and the title.
	Words string
}

// Rule is one thing learned.
type Rule struct {
	ID int64
	// CategoryID is the library it holds in, nil for every library.
	CategoryID *int64
	Kind       Kind
	// Key is the folded name, or the provider's id for a provider rule.
	Key string
	// Shown is the name as it was read.
	Shown string
	// Refuses says the name is not the target, rather than that it is.
	Refuses              bool
	Provider, ExternalID string
	WorkID               int64
	Title                string
	// Over is the provider of the reading the person passed over.
	Over      string
	Origin    Origin
	State     State
	CreatedAt int64
	Applied   int64
	AppliedAt int64
	// PartGroup and Part are where a person placed the file Shown names, for a numbering rule.
	PartGroup, Part int
}

// Targets says whether the rule names this work, by provider id or by the library's own.
func (r Rule) Targets(provider, externalID string, workID int64) bool {
	return r.ExternalID != "" && r.Provider == provider && r.ExternalID == externalID || r.WorkID != 0 && r.WorkID == workID
}

// Tie is what a candidate has in common with what was recognised beside it.
type Tie struct {
	// Related is a shared series or franchise, or a stated relation.
	Related bool
	// Maker is the same author, artist or studio.
	Maker bool
	// Work is the library work the candidate is, 0 for none; Parted says it holds parts, so another file of it is no duplicate.
	Work   int64
	Parted bool
}
