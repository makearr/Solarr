package model

import (
	"strconv"
	"strings"
)

// A unit no rule of its type settled is still placed when one candidate is clearly ahead of every other (plan/09 section 11).
const (
	// ClearLeadFloor is the least fit a candidate is placed with.
	ClearLeadFloor = 0.75
	// ClearLeadMargin is how far ahead of the next it has to be.
	ClearLeadMargin = 0.15
)

// EvidenceClearLead records a clear-lead placement: "<best> <next>", both fits.
const EvidenceClearLead = "clear_lead"

// Fit is how well a candidate matches what the files say, on the one scale every media type shares.
type Fit struct {
	Score float64
	// Contradiction names the hard fact that rules the candidate out ("year", "length", "maker", "number"); "" is none.
	Contradiction string
	// Work names the work whatever id lists it, so one work under two ids is told from two works.
	Work string
	// Title is the listed name, how to show a work not yet added.
	Title string
}

// LeadRule is a library's clear-lead rule. The zero value places nothing.
type LeadRule struct {
	// Threshold is the commit threshold: a fit reaching it is the type's own rules' to place, which refused it.
	Threshold float64
}

// Pick is the candidate to place although it is below the threshold, with the fits recorded in its evidence.
func (r LeadRule) Pick(candidates []Identification) (Identification, bool) {
	best := -1
	for index := range candidates {
		if best < 0 || candidates[index].fit() > candidates[best].fit() {
			best = index
		}
	}
	if best < 0 {
		return Identification{}, false
	}
	top := candidates[best]
	score := top.fit()
	if score < ClearLeadFloor || score >= r.Threshold || top.contradicted() {
		return Identification{}, false
	}
	next, others := 0.0, false
	for index := range candidates {
		if index == best || sameAnswer(top, candidates[index]) {
			continue
		}
		// A guess never outranks an assertion, however well it fits, and one work under two ids is merged before it is placed.
		if candidates[index].Precedence > top.Precedence || top.work() != "" && candidates[index].work() == top.work() {
			return Identification{}, false
		}
		next, others = max(next, candidates[index].fit()), true
	}
	// The slack keeps a lead of exactly the margin from being lost to rounding.
	if !others || score-next < ClearLeadMargin-1e-9 {
		return Identification{}, false
	}
	top.Confidence = score
	top.Evidence = append(append([]MatchEvidence(nil), top.Evidence...),
		MatchEvidence{Kind: EvidenceClearLead, Detail: fitText(score) + " " + fitText(next)})
	return top, true
}

// contradicted says a hard fact speaks against the candidate, as its fit or its own evidence has it.
func (i Identification) contradicted() bool {
	if i.Fit != nil && i.Fit.Contradiction != "" {
		return true
	}
	return i.fact("contradicted") == "true" || i.fact("accepted") == "false"
}

// work names the work whatever id lists it; "" when nothing says.
func (i Identification) work() string {
	if i.Fit != nil {
		return i.Fit.Work
	}
	title := i.fact("title")
	if title == "" {
		return ""
	}
	return strings.ToLower(title + "|" + i.fact("artist"))
}

func (i Identification) fact(kind string) string {
	for _, evidence := range i.Evidence {
		if evidence.Kind == kind {
			return evidence.Detail
		}
	}
	return ""
}

func (i Identification) fit() float64 {
	if i.Fit != nil {
		return i.Fit.Score
	}
	return i.Confidence
}

// sameAnswer says two candidates name one id, or one work of the library.
func sameAnswer(a, b Identification) bool {
	if a.WorkID != nil && b.WorkID != nil {
		return *a.WorkID == *b.WorkID
	}
	return a.ExternalID != nil && b.ExternalID != nil && a.ExternalID.Provider == b.ExternalID.Provider && a.ExternalID.ExternalID == b.ExternalID.ExternalID
}

func fitText(score float64) string { return strconv.FormatFloat(score, 'f', 2, 64) }
