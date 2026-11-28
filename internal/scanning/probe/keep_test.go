package probe_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/probe"
)

// What a scan probed is kept as it is, so the sweep has no file left to read; with end verification on it is the sweep's.
func TestKeep_WhatAScanProbedTheSweepNeedNotReadAgain(t *testing.T) {
	for _, verify := range []bool{false, true} {
		physical := library.NewPhysical(newLibrary(t))
		if _, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
			{RelPath: "a.flac", SizeBytes: 3, QuickHash: "a", FirstSeenAt: time.Unix(0, 0)},
			{RelPath: "b.flac", SizeBytes: 3, QuickHash: "b", FirstSeenAt: time.Unix(0, 0)},
		}); err != nil {
			t.Fatal(err)
		}
		job := probe.NewJob(probe.Config{
			Physical: physical, Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: t.TempDir(), Online: true}}, Tool: &fakeTool{},
			VerifyFiles: func() bool { return verify }, Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		})
		measured := mediatool.Measured{FormatName: "flac", AudioCodec: "flac", Duration: time.Second}
		if err := job.Keep(t.Context(), 1, map[string]mediatool.Probe{"a.flac": {Path: "/x/a.flac", Measured: measured}, "gone.flac": {Path: "/x/gone.flac"}}); err != nil {
			t.Fatal(err)
		}
		left, err := physical.ListUnmeasured(t.Context(), 0, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, file := range left {
			paths = append(paths, file.RelPath)
		}
		want := 1
		if verify {
			want = 2
		}
		if len(paths) != want || paths[len(paths)-1] != "b.flac" {
			t.Errorf("verify %v: left unmeasured = %q, want %d ending in b.flac", verify, paths, want)
		}
	}
}
