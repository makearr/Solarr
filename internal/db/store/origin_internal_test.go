package store

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/origin"
)

func TestReportDuration_NamesWhoseWriteRanLong(t *testing.T) {
	for _, hard := range []time.Duration{time.Hour, time.Millisecond} {
		var out bytes.Buffer
		opened := &Store{config: Config{Name: "library", WriteWarn: time.Millisecond, WriteHard: hard}, logger: slog.New(slog.NewTextHandler(&out, nil))}
		opened.reportDuration(&writeOp{ctx: origin.With(context.Background(), "job library.cleanup")}, 10*time.Millisecond, 0)
		if !strings.Contains(out.String(), `for="job library.cleanup"`) {
			t.Errorf("hard budget %s logged %q", hard, out.String())
		}
	}
}
