package score

import (
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/model"
)

// gateStatus separates "actively violates the requirement" from "not measured
// yet" -- a pending probe is not a proven violation, so the latter becomes DEFER.
type gateStatus int

const (
	gatePassed gateStatus = iota
	gateFailed
	gateMissing
)

type gateOutcome struct {
	result model.GateResult
	status gateStatus
}

// unmeasuredFact marks a GateResult.Got produced when a field hasn't been probed
// -- EvaluateWithLanguage reads it back to pick DEFER over REJECT.
const unmeasuredFact = "unmeasured"

// evaluateGates runs every configured requirement -- never stops at the first
// failure, so a rejected candidate's UI can show everything wrong at once (ADR-40).
func evaluateGates(require Requirements, tiers map[string][][]string, target Target, hasTarget bool, size targetResult, facts Facts) (gates []model.GateResult, rejections []model.Rejection, deferrals []model.Deferral, outcome model.Outcome) {
	var outcomes []gateOutcome

	// Only a release somebody offers is refused; a file that is already here keeps its place.
	if source := facts.File.Source; facts.Release.Protocol != "" && slices.Contains(RefusedSources, source) &&
		!slices.Contains(require.AllowSources, source) && !ranksSource(tiers["source"], source) {
		outcomes = append(outcomes, gateOutcome{model.GateResult{Gate: "source", Wanted: "a web, disc or broadcast copy", Got: source}, gateFailed})
	}

	if require.Resolution != nil {
		outcomes = append(outcomes, resolutionGate(*require.Resolution, tiers["resolution"], facts.File.Resolution))
	}
	if require.AudioLanguage != nil {
		outcomes = append(outcomes, requireAnyOfGate("audio_language", require.AudioLanguage.AnyOf, facts.File.AudioLanguages))
	}
	if require.Bitrate == "reject_below_tier_min" {
		outcomes = append(outcomes, bitrateMinimumGate(target, hasTarget, facts.File.OverallBitrate))
	}
	if require.Size == "reject_outside_range" {
		outcomes = append(outcomes, sizeRangeGate(size.target, size.hasTarget, facts.File.OverallBitrate))
	}
	if len(require.RejectCodecs) > 0 {
		outcomes = append(outcomes, rejectCodecsGate(require.RejectCodecs, facts.File.VideoCodec, facts.File.AudioCodec))
	}

	worst := gatePassed
	for _, one := range outcomes {
		gates = append(gates, one.result)
		switch one.status {
		case gateFailed:
			rejections = append(rejections, model.Rejection{Rule: one.result.Gate, Field: one.result.Gate, Wanted: one.result.Wanted, Got: one.result.Got})
			worst = gateFailed
		case gateMissing:
			deferrals = append(deferrals, model.Deferral{Reason: "unmeasured:" + one.result.Gate})
			if worst != gateFailed {
				worst = gateMissing
			}
		}
	}

	switch worst {
	case gateFailed:
		outcome = model.OutcomeReject
	case gateMissing:
		outcome = model.OutcomeDefer
	default:
		outcome = model.OutcomeAccept
	}
	return gates, rejections, deferrals, outcome
}

// ranksSource says a profile lists the source among the ones it ranks, which accepts it.
func ranksSource(groups [][]string, source string) bool {
	_, found := rankInGroups(groups, source)
	return found
}

func resolutionGate(want ResolutionRange, groups [][]string, actual string) gateOutcome {
	wanted := fmt.Sprintf("%s..%s", want.Max, want.Min)
	if actual == "" {
		return gateOutcome{model.GateResult{Gate: "resolution", Passed: false, Wanted: wanted, Got: unmeasuredFact}, gateMissing}
	}
	if groups == nil {
		// No tiers.resolution to resolve the bound against -- nothing to gate on.
		return gateOutcome{model.GateResult{Gate: "resolution", Passed: true, Wanted: wanted, Got: actual}, gatePassed}
	}
	actualRank, actualFound := rankInGroups(groups, actual)
	minRank, minFound := rankInGroups(groups, want.Min)
	maxRank, maxFound := rankInGroups(groups, want.Max)
	if !actualFound || !minFound || !maxFound {
		return gateOutcome{model.GateResult{Gate: "resolution", Passed: false, Wanted: wanted, Got: actual}, gateMissing}
	}
	passed := actualRank >= maxRank && actualRank <= minRank
	result := model.GateResult{Gate: "resolution", Passed: passed, Wanted: wanted, Got: actual}
	if passed {
		return gateOutcome{result, gatePassed}
	}
	return gateOutcome{result, gateFailed}
}

func requireAnyOfGate(name string, want []string, present []string) gateOutcome {
	wanted := "any of [" + strings.Join(want, " ") + "]"
	if len(present) == 0 {
		return gateOutcome{model.GateResult{Gate: name, Passed: false, Wanted: wanted, Got: unmeasuredFact}, gateMissing}
	}
	got := strings.Join(present, " ")
	for _, language := range want {
		if containsFold(present, language) {
			return gateOutcome{model.GateResult{Gate: name, Passed: true, Wanted: wanted, Got: got}, gatePassed}
		}
	}
	return gateOutcome{model.GateResult{Gate: name, Passed: false, Wanted: wanted, Got: got}, gateFailed}
}

func bitrateMinimumGate(target Target, hasTarget bool, overallBitsPerSecond int64) gateOutcome {
	if !hasTarget {
		return gateOutcome{model.GateResult{Gate: "bitrate_min", Passed: true, Wanted: "n/a", Got: "no matching target"}, gatePassed}
	}
	if overallBitsPerSecond <= 0 {
		return gateOutcome{model.GateResult{Gate: "bitrate_min", Passed: false, Wanted: target.Min, Got: unmeasuredFact}, gateMissing}
	}
	minRate, err := parseBitRate(target.Min)
	if err != nil {
		return gateOutcome{model.GateResult{Gate: "bitrate_min", Passed: true, Wanted: target.Min, Got: "invalid target"}, gatePassed}
	}
	passed := float64(overallBitsPerSecond) >= minRate
	result := model.GateResult{Gate: "bitrate_min", Passed: passed, Wanted: target.Min, Got: fmt.Sprintf("%d bps", overallBitsPerSecond)}
	if passed {
		return gateOutcome{result, gatePassed}
	}
	return gateOutcome{result, gateFailed}
}

// sizeRangeGate refuses a size per minute below the matching quality's minimum or above its maximum. A size that could
// not be worked out (no runtime) or a quality with no range is not held against the release.
func sizeRangeGate(target Target, hasTarget bool, overallBitsPerSecond int64) gateOutcome {
	wanted := target.Min + ".." + target.Max
	if !hasTarget || overallBitsPerSecond <= 0 {
		return gateOutcome{model.GateResult{Gate: "size_range", Passed: true, Wanted: wanted, Got: "not measured"}, gatePassed}
	}
	got := float64(overallBitsPerSecond)
	result := model.GateResult{Gate: "size_range", Wanted: wanted, Got: fmt.Sprintf("%.1f MB/min", got*60/8/1_000_000)}
	if minimum, err := parseBitRate(target.Min); target.Min != "" && err == nil && got < minimum {
		return gateOutcome{result, gateFailed}
	}
	if maximum, err := parseBitRate(target.Max); target.Max != "" && err == nil && got > maximum {
		return gateOutcome{result, gateFailed}
	}
	result.Passed = true
	return gateOutcome{result, gatePassed}
}

// rejectCodecsGate checks both video and audio codec fields, since "codec" means
// different things per media type, and this stays the one interpreter for both.
func rejectCodecsGate(rejected []string, videoCodec, audioCodec string) gateOutcome {
	wanted := "not [" + strings.Join(rejected, " ") + "]"
	if videoCodec == "" && audioCodec == "" {
		// A reject list rules out named codecs only; an unnamed one is allowed and the probe judges it after the grab.
		return gateOutcome{model.GateResult{Gate: "reject_codecs", Passed: true, Wanted: wanted, Got: unmeasuredFact}, gatePassed}
	}
	for _, codec := range rejected {
		if strings.EqualFold(codec, videoCodec) || strings.EqualFold(codec, audioCodec) {
			got := videoCodec
			if strings.EqualFold(codec, audioCodec) {
				got = audioCodec
			}
			return gateOutcome{model.GateResult{Gate: "reject_codecs", Passed: false, Wanted: wanted, Got: got}, gateFailed}
		}
	}
	got := videoCodec
	if got == "" {
		got = audioCodec
	}
	return gateOutcome{model.GateResult{Gate: "reject_codecs", Passed: true, Wanted: wanted, Got: got}, gatePassed}
}
