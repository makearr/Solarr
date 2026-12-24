package app

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestOrphanJob_NeverRunsInSafeMode(t *testing.T) {
	running := newGoldenServer(t).process
	var out bytes.Buffer
	running.logger = slog.New(slog.NewTextHandler(&out, nil))
	running.config.SafeMode = true
	if err := running.orphanJob().Run(t.Context(), jobs.Job{Type: "downloads.orphan_cleanup"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "skipped: safe mode") {
		t.Errorf("log = %q, want the run skipped", out.String())
	}
}

func TestMayRetryDownloads_NeverInSafeMode(t *testing.T) {
	running := newGoldenServer(t).process
	if !running.mayRetryDownloads() {
		t.Fatal("an ordinary instance may not retry")
	}
	running.config.SafeMode = true
	if running.mayRetryDownloads() {
		t.Error("safe mode may retry")
	}
	running.config.SafeMode = false
	if err := running.cache.SetSolarrMode(t.Context(), clock.NewSystem(), settings.ModePauseDownloads); err != nil {
		t.Fatal(err)
	}
	if running.mayRetryDownloads() {
		t.Error("a mode that pauses downloads may retry")
	}
}
