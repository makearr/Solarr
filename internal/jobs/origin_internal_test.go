package jobs

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/platform/origin"
)

func TestRunWithRecovery_NamesTheJobForWhatItWrites(t *testing.T) {
	var who string
	handler := HandlerFunc(func(ctx context.Context, _ Job) error { who = origin.From(ctx); return nil })
	if err := runWithRecovery(context.Background(), handler, Job{Type: "library.cleanup"}); err != nil || who != "job library.cleanup" {
		t.Errorf("origin = %q, %v", who, err)
	}
}
