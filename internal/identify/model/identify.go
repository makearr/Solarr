package model

import (
	"context"
	"strconv"
	"strings"
)

// ExternalID is one provider's identity for a work; its Confidence is the provider's mapping confidence, distinct from an Identification's.
type ExternalID struct {
	Provider   string
	ExternalID string
	Confidence float64
	// Title, Date and Creator say what the id is to a person choosing between ids: as the provider answered, else as the
	// folder reads; empty when nothing is known. They never identify the work.
	Title, Date, Creator string
	// Picture is the provider's image of the id (a poster or cover), when it gave one.
	Picture string
}

// Seen is what a stored suggestion said of itself, for a person's pick of it; empty when they named an id no suggestion held.
type Seen struct{ Title, Date string }

// Described is the id with what a person sees of it, a blank Title falling back to fallback so a candidate is never nameless.
func (id ExternalID) Described(fallback, date, creator string) ExternalID {
	if id.Title == "" {
		id.Title = fallback
	}
	if id.Date == "" {
		id.Date = date
	}
	if id.Creator == "" {
		id.Creator = creator
	}
	return id
}

// EvidenceLength marks a picture match of another length than the file; its detail is the match's seconds.
const EvidenceLength = "length"

// WithPicture adds the provider's image of a candidate to its evidence, when it gave one.
func WithPicture(evidence []MatchEvidence, url string) []MatchEvidence {
	if url == "" {
		return evidence
	}
	return append(evidence, MatchEvidence{Kind: "picture", Detail: url})
}

// YearDate is a year as a candidate's date, "" when unknown.
func YearDate(year int) string {
	if year <= 0 {
		return ""
	}
	return strconv.Itoa(year)
}

// Evidence is the id's description as the evidence a candidate shows.
func (id ExternalID) Evidence() []MatchEvidence {
	var evidence []MatchEvidence
	if id.Title != "" {
		evidence = append(evidence, MatchEvidence{Kind: "parse", Detail: id.Title})
	}
	if id.Date != "" {
		evidence = append(evidence, MatchEvidence{Kind: "date", Detail: id.Date})
	}
	if id.Creator != "" {
		evidence = append(evidence, MatchEvidence{Kind: "creator", Detail: id.Creator})
	}
	if id.Picture != "" {
		evidence = append(evidence, MatchEvidence{Kind: "picture", Detail: id.Picture})
	}
	return evidence
}

// LocalProviderPrefix starts the provider of an identity a library made up itself (an unverified album), no source's.
const LocalProviderPrefix = "local:"

// Local says the id is a library's own, not a source's: the work it names is unverified.
func (id ExternalID) Local() bool { return strings.HasPrefix(id.Provider, LocalProviderPrefix) }

// FileRef is what an Identifier needs to locate bytes and look up prior identity, with no behaviour of its own. MediaObjectID and RootFolderID are optional (ADR-48) because import units are identified before either exists; RelPath is always set.
type FileRef struct {
	MediaObjectID *int64
	RootFolderID  *int64
	RelPath       string
}

// Identification is one strategy's answer to "what is this file" -- ranked, not
// asserted, since core decides which of several to believe (ADR-24).
type Identification struct {
	// Strategy names which kind of evidence this came from: "hash" | "embedded-tag" |
	// "fingerprint" | "xml" | "parse" | "provenance".
	Strategy string
	// WorkID is nil when the file's external identity is known but has no local work
	// yet -- the caller resolves ExternalID to a work (or creates one) separately;
	// this package does no such lookup.
	WorkID     *int64
	ExternalID *ExternalID
	// Precedence is what kind of evidence this is, and alone decides that an assertion
	// outranks a guess; Confidence is how likely it is to be right, on one calibrated scale
	// that a single threshold is compared with (2026-09-24).
	Precedence Precedence
	Confidence float64
	Evidence   []MatchEvidence
	// Fit is the shared evidence score of a searched candidate; nil judges it by Confidence.
	Fit *Fit
	// ProviderTop marks the search's own first answer, which stays among the first suggestions whatever its fit.
	ProviderTop bool `json:",omitempty"`
}

// Precedence ranks kinds of evidence, strongest last so the zero value is the weakest.
type Precedence int

// The kinds of evidence, weakest first.
const (
	// PrecedenceInferred is borrowed from a neighbour, such as a folder sibling.
	PrecedenceInferred Precedence = iota
	// PrecedenceSearched is a lookup by what the file says or sounds like.
	PrecedenceSearched
	// PrecedenceMatched is a whole structure fitting, such as a folder against a tracklist.
	PrecedenceMatched
	// PrecedenceAsserted is an identifier the file or a person states outright.
	PrecedenceAsserted
)

// Identifier is one identification strategy, registered per media type. Core owns
// the chain and the ordering (RunChain); a strategy only ever answers "what do I
// think this file is" for the one thing it knows how to check (ADR-24).
type Identifier interface {
	Name() string
	// Order is where this strategy runs in the chain; lower runs first. Cheaper,
	// more reliable strategies (an embedded MBID) belong before expensive ones
	// (acoustic fingerprinting) so RunChain can stop before paying for the latter.
	Order() int
	Identify(ctx context.Context, f FileRef) ([]Identification, error)
}
