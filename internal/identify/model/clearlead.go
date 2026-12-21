package model

import "strconv"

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
	if score < ClearLeadFloor || score >= r.Threshold || (top.Fit != nil && top.Fit.Contradiction != "") {
		return Identification{}, false
	}
	next, others := 0.0, false
	for index := range candidates {
		if index == best || sameAnswer(top, candidates[index]) {
			continue
		}
		if work := candidates[index].Fit; top.Fit != nil && work != nil && work.Work == top.Fit.Work {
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
