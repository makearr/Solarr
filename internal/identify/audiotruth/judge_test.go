package audiotruth

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func slice(mid, top float64) model.BandLevel { return model.BandLevel{MidDB: &mid, TopDB: &top} }

func TestJudgeSlices(t *testing.T) {
	quiet := slice(-80, -120)
	wall, open := slice(-40, -95), slice(-40, -60)
	cases := []struct {
		name   string
		slices []model.BandLevel
		want   Origin
	}{
		{"every slice walled", []model.BandLevel{wall, wall, wall}, OriginSuspect},
		{"two walled, one quiet", []model.BandLevel{wall, quiet, wall}, OriginSuspect},
		{"one walled, two quiet", []model.BandLevel{wall, quiet, quiet}, OriginUnknown},
		{"the only slice walled", []model.BandLevel{wall}, OriginSuspect},
		{"one with top end clears", []model.BandLevel{wall, open, wall}, OriginNone},
		{"nothing readable", []model.BandLevel{quiet, quiet}, OriginUnknown},
		{"loud treble leaves noise above the wall", []model.BandLevel{slice(-40, -70), slice(-40, -70)}, OriginSuspect},
		{"a steep but natural roll-off", []model.BandLevel{slice(-40, -69.9), slice(-40, -69.9)}, OriginNone},
	}
	for _, c := range cases {
		if got := JudgeSlices(c.slices); got != c.want {
			t.Errorf("%s = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestSliceStarts(t *testing.T) {
	for length, want := range map[float64][]float64{200: {40, 100, 160}, 40: {8, 10}, 20: {0}} {
		if got := SliceStarts(length); !slices.Equal(got, want) {
			t.Errorf("SliceStarts(%v) = %v, want %v", length, got, want)
		}
	}
}

func TestFacts_Verdicts(t *testing.T) {
	whole := Facts{ContainerMs: 200_000, Lossless: true, Decoded: true, DecodedMs: 200_000}
	with := func(change func(*Facts)) Facts {
		out := whole
		change(&out)
		return out
	}
	cases := []struct {
		name                               string
		facts                              Facts
		known                              int64
		truncated, silent, corrupt, shortr bool
	}{
		{name: "whole", facts: whole, known: 200_000},
		{name: "just enough", facts: with(func(f *Facts) { f.DecodedMs = 170_000 })},
		{name: "cut", facts: with(func(f *Facts) { f.DecodedMs = 169_000 }), truncated: true},
		{name: "cut but not decoded", facts: with(func(f *Facts) { f.DecodedMs, f.Decoded = 0, false })},
		{name: "cut DSD", facts: with(func(f *Facts) { f.DecodedMs, f.DSD = 10_000, true })},
		{name: "half silent", facts: with(func(f *Facts) { f.SilenceMs = 100_000 })},
		{name: "mostly silent", facts: with(func(f *Facts) { f.SilenceMs = 101_000 }), silent: true},
		{name: "errors and lost samples", facts: with(func(f *Facts) { f.DecodeErrors, f.DecodedMs = 1, 199_900 }), corrupt: true},
		{name: "errors and another checksum", facts: with(func(f *Facts) { f.DecodeErrors, f.FlacMD5 = 1, MD5Mismatch }), corrupt: true},
		{name: "errors after the last sample", facts: with(func(f *Facts) { f.DecodeErrors = 4 })},
		{name: "errors and a matching checksum", facts: with(func(f *Facts) { f.DecodeErrors, f.DecodedMs, f.FlacMD5 = 1, 199_900, MD5OK })},
		{name: "errors and a rounding difference", facts: with(func(f *Facts) { f.DecodeErrors, f.DecodedMs = 1, 199_981 })},
		{name: "errors with no stated length", facts: with(func(f *Facts) { f.DecodeErrors, f.ContainerMs = 1, 0 })},
		{name: "errors in DSD, whose length says nothing", facts: with(func(f *Facts) { f.DecodeErrors, f.DecodedMs, f.DSD = 1, 100_000, true })},
		{name: "decode errors in a lossy file", facts: with(func(f *Facts) { f.DecodeErrors, f.Lossless, f.DecodedMs = 1, false, 199_000 })},
		{name: "a preview of a long track", facts: with(func(f *Facts) { f.ContainerMs, f.DecodedMs = 30_000, 30_000 }), known: 250_000, shortr: true},
		{name: "a genuine short track", facts: with(func(f *Facts) { f.ContainerMs, f.DecodedMs = 30_000, 30_000 }), known: 31_000},
		{name: "under half but by little", facts: with(func(f *Facts) { f.ContainerMs, f.DecodedMs = 40_000, 40_000 }), known: 90_000},
		{name: "a shorter edit", facts: with(func(f *Facts) { f.ContainerMs, f.DecodedMs = 200_000, 200_000 }), known: 390_000},
	}
	for _, c := range cases {
		got := [4]bool{c.facts.Truncated(), c.facts.SilencePadded(), c.facts.Corrupt(), c.facts.ShorterThanKnown(c.known)}
		if want := [4]bool{c.truncated, c.silent, c.corrupt, c.shortr}; got != want {
			t.Errorf("%s = %v, want %v (truncated, silent, corrupt, shorter than known)", c.name, got, want)
		}
	}
}
