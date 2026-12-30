package music

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/audiotruth"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

type measured struct {
	facts audiotruth.Facts
	err   error
}

func (m measured) Measure(context.Context, string, mediatool.Measured) (audiotruth.Facts, error) {
	return m.facts, m.err
}

func TestAudioGate_RefusesByItsSwitchesAndFailsOpen(t *testing.T) {
	bad := audiotruth.Facts{
		ContainerMs: 252_000, Lossless: true, Decoded: true, DecodedMs: 29_000, SilenceMs: 200_000, DecodeErrors: 3,
		LossyOrigin: audiotruth.OriginSuspect,
	}
	unit := inspect.Unit{Media: []inspect.File{{RelPath: "01.flac"}}}
	tags := Resolved{
		Tags: &BatchTags{byPath: map[string]mediatool.Tags{}, measured: map[string]mediatool.Measured{"/in/01.flac": {Duration: 252 * time.Second}}},
		Path: func(file model.FileRef) (string, bool) { return "/in/" + file.RelPath, true },
	}
	all := AudioGates{Checks: true, Truncated: true, Silence: true, Corrupt: true}
	cases := []struct {
		name  string
		gates AudioGates
		err   error
		rules []string
		lossy bool
	}{
		{name: "all on", gates: all, rules: []string{model.RuleAudioTruncated, model.RuleAudioSilencePadded, model.RuleAudioCorrupt}, lossy: true},
		{name: "only truncated", gates: AudioGates{Checks: true, Truncated: true}, rules: []string{model.RuleAudioTruncated}, lossy: true},
		{name: "only silence", gates: AudioGates{Checks: true, Silence: true}, rules: []string{model.RuleAudioSilencePadded}, lossy: true},
		{name: "only corrupt", gates: AudioGates{Checks: true, Corrupt: true}, rules: []string{model.RuleAudioCorrupt}, lossy: true},
		{name: "checks off", gates: AudioGates{Truncated: true, Silence: true, Corrupt: true}},
		{name: "could not be measured", gates: all, err: errors.New("timed out")},
	}
	for _, c := range cases {
		gate := AudioGate{Measurer: measured{facts: bad, err: c.err}, Gates: func(int64) AudioGates { return c.gates }}
		rejections, lossy := gate.inspect(t.Context(), 1, unit, tags, slog.New(slog.DiscardHandler))
		var rules []string
		for _, rejection := range rejections {
			rules = append(rules, rejection.Rule)
		}
		if !reflect.DeepEqual(rules, c.rules) || (len(lossy) == 1) != c.lossy {
			t.Errorf("%s: rules %v, lossy %v; want %v, %t", c.name, rules, lossy, c.rules, c.lossy)
		}
	}
	gate := AudioGate{Measurer: measured{facts: bad}, Gates: func(int64) AudioGates { return AudioGates{Checks: true, Truncated: true} }}
	rejections, _ := gate.inspect(t.Context(), 1, unit, tags, slog.New(slog.DiscardHandler))
	refused := batch.RejectedError{MediaType: "music", Rejections: rejections}
	if got, want := refused.Error(), "the audio check failed: cut short (01.flac: decodes 0:29 of 4:12)"; got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}
}

type recordedCommit struct {
	UnitCommitter
	lossy []map[string][]model.BandLevel
}

func (r *recordedCommit) CommitMatchedUnit(
	_ context.Context, _ string, _ inspect.Unit, _ model.Identification, tags Resolved, _ int64, _ *AlbumPlacement, _ []string, _, _ string,
) (Placed, error) {
	r.lossy = append(r.lossy, tags.LossyOrigin)
	return Placed{}, nil
}

// The automatic import places nothing of a unit a gate refuses, and hands the lossy origin on for the upgrade check.
func TestPlaceUnit_AGateStopsTheCommitAndALossyOriginTravelsWithIt(t *testing.T) {
	for _, decoded := range []int64{29_000, 252_000} {
		committer := &recordedCommit{}
		importer := NewImporter(ImporterConfig{Committer: committer, Audio: &AudioGate{
			Measurer: measured{facts: audiotruth.Facts{ContainerMs: 252_000, Decoded: true, DecodedMs: decoded, LossyOrigin: audiotruth.OriginSuspect, Slices: []model.BandLevel{{}}}},
			Gates:    func(int64) AudioGates { return AudioGates{Checks: true, Truncated: true} },
		}})
		unit := inspect.Unit{Media: []inspect.File{{RelPath: "01.flac"}}}
		read := &identifiedBatch{
			tags: Resolved{
				Tags: &BatchTags{measured: map[string]mediatool.Measured{"/in/01.flac": {Duration: 252 * time.Second}}},
				Path: func(file model.FileRef) (string, bool) { return "/in/" + file.RelPath, true },
			},
			results: []model.ChainResult{{Best: &model.Identification{}}}, matched: []*AlbumPlacement{nil},
		}
		_, err := albumUnits{importer: importer}.PlaceUnit(t.Context(), batch.Request{UnitIDs: []int64{1}}, unit,
			works.Identified[albumPlan]{Plan: albumPlan{read: read}})
		var refused *batch.RejectedError
		if decoded == 29_000 {
			if !errors.As(err, &refused) || len(committer.lossy) != 0 {
				t.Errorf("cut short: err %v, commits %d; want refused and nothing committed", err, len(committer.lossy))
			}
			continue
		}
		if err != nil || len(committer.lossy) != 1 || len(committer.lossy[0]) != 1 {
			t.Errorf("whole: err %v, commits %+v; want one commit carrying the lossy origin", err, committer.lossy)
		}
	}
}
