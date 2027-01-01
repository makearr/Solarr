package model

import (
	"cmp"
	"slices"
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

// EvidenceOtherType marks a reading of the files as another media type, which its own library never places by id.
const EvidenceOtherType = "other_type"

// Fit is how well a candidate matches what the files say, on the one scale every media type shares.
type Fit struct {
	Score float64
	// Contradiction names the hard fact that rules the candidate out ("year", "length", "maker", "number"); "" is none.
	Contradiction string
	// Work names the work whatever id lists it, so one work under two ids is told from two works.
	Work string
	// Title is the listed name, how to show a work not yet added.
	Title string
	// Unsure says the title is one of several's, so the fit alone never places the candidate.
	Unsure bool `json:",omitempty"`
	// Shares is what each signal added to the confidence, for the "why".
	Shares []SignalShare `json:",omitempty"`
}

// LeadRule is a library's clear-lead rule. The zero value places nothing.
type LeadRule struct {
	// On is the library's switch; the lead and the exclusions decide, whatever the fit is against the commit threshold.
	On bool
	// Rivals are what other media types read in the same files; they compete for the lead and are never the pick.
	Rivals []Identification
}

// RankReadings is one type's candidates and other types' readings in one list by fit, its own first on a tie.
func RankReadings(own, rivals []Identification) []Identification {
	if len(rivals) == 0 {
		return own
	}
	out := make([]Identification, 0, len(own)+len(rivals))
	for _, candidate := range own {
		if candidate.Fit != nil {
			candidate.Confidence = candidate.Fit.Score
		}
		candidate.Evidence = slices.DeleteFunc(slices.Clone(candidate.Evidence), func(e MatchEvidence) bool { return e.Kind == EvidenceClearLead })
		out = append(out, candidate)
	}
	out = append(out, rivals...)
	slices.SortStableFunc(out, func(a, b Identification) int { return cmp.Compare(b.fit(), a.fit()) })
	return keepProviderTop(out)
}

// shownFirst is how many suggestions a person sees at a glance.
const shownFirst = 3

// keepProviderTop lifts the provider's first hit to the last of the first few: a provider finds a work by names its
// answer does not show, which no fit can score.
func keepProviderTop(list []Identification) []Identification {
	at := slices.IndexFunc(list, func(c Identification) bool { return c.ProviderTop && c.OtherType() == "" })
	if at < shownFirst {
		return list
	}
	top := list[at]
	copy(list[shownFirst:at+1], list[shownFirst-1:at])
	list[shownFirst-1] = top
	return list
}

// Parsed is the title the candidate was read by, "" when its evidence names none.
func (i Identification) Parsed() string { return i.fact("parse") }

// Dated is when the candidate's work was released, "" when its evidence says nothing.
func (i Identification) Dated() string { return i.fact("date") }

// OtherType is the media type a reading of another type belongs to; "" for a candidate of the library's own.
func (i Identification) OtherType() string { return i.fact(EvidenceOtherType) }

// Pick is the candidate to place although no rule of its type did, with the fits recorded in its evidence.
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
	if !r.On || score < ClearLeadFloor || top.contradicted() || top.Fit != nil && top.Fit.Unsure {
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
	for _, rival := range r.Rivals {
		if rival.Precedence > top.Precedence {
			return Identification{}, false
		}
		next, others = max(next, rival.fit()), true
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

// SuggestionCeiling is the most a suggestion nothing placed is shown with.
const SuggestionCeiling = 0.85

// ByFit orders suggestions by their fit and shows each with it, so a number never stands for a provider's rank alone.
func ByFit(candidates []Identification) []Identification {
	if !slices.ContainsFunc(candidates, func(c Identification) bool { return c.Fit != nil }) {
		return candidates
	}
	out := slices.Clone(candidates)
	for index := range out {
		if fit := out[index].Fit; fit != nil {
			out[index].Confidence = max(0.01, min(fit.Score, SuggestionCeiling))
			if fit.Contradiction != "" {
				out[index].Confidence /= 2
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Identification) int { return cmp.Compare(b.Confidence, a.Confidence) })
	return keepProviderTop(out)
}
