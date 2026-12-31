package match

import (
	"cmp"
	"math"
	"slices"

	"github.com/makearr/Solarr/internal/identify/model"
)

// Kind is what a signal compares.
type Kind string

// The signal kinds; a profile weighs the ones its media type knows.
const (
	KindTitle       Kind = "title"
	KindDate        Kind = "date"
	KindMaker       Kind = "maker"
	KindNumber      Kind = "number"
	KindEpisode     Kind = "episode"
	KindRuntime     Kind = "runtime"
	KindFolder      Kind = "folder"
	KindTags        Kind = "tags"
	KindID          Kind = "id"
	KindFingerprint Kind = "fingerprint"
	KindHash        Kind = "hash"
	KindFormat      Kind = "format"
	KindSiblings    Kind = "siblings"
	KindRelation    Kind = "relation"
	// KindLearned is what a person's corrections say; its weight is capped so it never decides alone.
	KindLearned Kind = "learned"
)

// Source is where a signal was read, and the group of signals that are not independent of each other.
type Source string

// The sources. A folder name copied from the file name is SourceName, not SourceFolder.
const (
	SourceName    Source = "name"
	SourceFolder  Source = "folder"
	SourceTags    Source = "tags"
	SourceProbe   Source = "probe"
	SourceLibrary Source = "library"
	SourceLearned Source = "learned"
)

// Signal is one piece of evidence for or against a candidate. An unknown comparison is no Signal: it is left out.
type Signal struct {
	Kind   Kind
	Source Source
	// Agreement is 0 (contradicts) to 1 (agrees), 0.5 says nothing.
	Agreement float64
	// Reliability is how far the source can be believed for this file, 0 to 1.
	Reliability float64
	// Contradiction is a hard fact that rules the candidate out, however much else agrees.
	Contradiction bool
}

// Weight is the log-odds a fully reliable signal of one kind adds when it agrees and takes away when it does not.
type Weight struct{ Agree, Disagree float64 }

// Profile is one media type's calibration, handed in by the type.
type Profile struct {
	// Bias is the log-odds before any signal.
	Bias    float64
	Weights map[Kind]Weight
}

const (
	// contradictedCap is the highest confidence a hard contradiction leaves.
	contradictedCap = 0.3
	// learnedCap bounds what corrections can add or take away (ADR-45).
	learnedCap = 1.0
)

// Verdict is the calibrated confidence of a candidate and why.
type Verdict struct {
	Confidence float64
	// Contradiction is the kind of the first hard contradiction, "" when none.
	Contradiction Kind
	// Shares are the counted signals, largest effect first.
	Shares []model.SignalShare
}

// Combine adds independent signals in log-odds. Signals of one kind from one source count once, the strongest.
func Combine(profile Profile, signals []Signal) Verdict {
	type group struct {
		kind   Kind
		source Source
	}
	counted := map[group]model.SignalShare{}
	var order []group
	var contradiction Kind
	for _, signal := range signals {
		if signal.Contradiction && contradiction == "" {
			contradiction = signal.Kind
		}
		share := model.SignalShare{Kind: string(signal.Kind), Source: string(signal.Source), Agreement: clamp(signal.Agreement, 0, 1), Reliability: clamp(signal.Reliability, 0, 1)}
		share.Share = profile.share(signal.Kind, share.Agreement, share.Reliability)
		key := group{signal.Kind, signal.Source}
		held, ok := counted[key]
		if !ok {
			order = append(order, key)
		}
		if !ok || math.Abs(share.Share) > math.Abs(held.Share) {
			counted[key] = share
		}
	}
	logOdds, learned := profile.Bias, 0.0
	verdict := Verdict{Contradiction: contradiction}
	for _, key := range order {
		share := counted[key]
		if key.kind == KindLearned {
			learned += share.Share
		} else {
			logOdds += share.Share
		}
		verdict.Shares = append(verdict.Shares, share)
	}
	logOdds += clamp(learned, -learnedCap, learnedCap)
	slices.SortStableFunc(verdict.Shares, func(a, b model.SignalShare) int { return cmp.Compare(math.Abs(b.Share), math.Abs(a.Share)) })
	verdict.Confidence = 1 / (1 + math.Exp(-logOdds))
	if contradiction != "" {
		verdict.Confidence = min(verdict.Confidence, contradictedCap)
	}
	return verdict
}

func (p Profile) share(kind Kind, agreement, reliability float64) float64 {
	weight := p.Weights[kind]
	lean := 2*agreement - 1
	if lean < 0 {
		return reliability * weight.Disagree * lean
	}
	return reliability * weight.Agree * lean
}

func clamp(value, low, high float64) float64 { return min(max(value, low), high) }
