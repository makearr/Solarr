package mediatool_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestDecodeTailDecodesOnlyTheLastSecondsOfALongFileAndReportsAFailure(t *testing.T) {
	var args []string
	runner := &fakeRunner{
		respond: func(string, string) ([]byte, error) {
			return nil, errors.New("Invalid data found when processing input")
		},
		record: func(got []string) { args = slices.Clone(got) },
	}
	tool := mediatool.New(runner, 1)
	err := tool.DecodeTail(t.Context(), "/library/Lantern/film.mkv", 90*time.Minute)
	if err == nil {
		t.Fatal("DecodeTail = nil, want the failure")
	}
	if want := []string{"-v", "error", "-xerror", "-nostdin", "-protocol_whitelist", "file", "-ss", "5392.0", "-i", "/library/Lantern/film.mkv", "-t", "8", "-f", "null", "-"}; !slices.Equal(args, want) {
		t.Errorf("args = %q, want %q", args, want)
	}
	runner.calls = 0
	if err := tool.DecodeTail(t.Context(), "/library/Lantern/short.mkv", 10*time.Second); err != nil || runner.calls != 0 {
		t.Errorf("a file under half a minute: err = %v, calls = %d, want neither", err, runner.calls)
	}
}

func TestDecodeTailSaysNothingOfAFileItCouldNotReadInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		err := mediatool.New(&stuckRunner{}, 1).DecodeTail(t.Context(), "/library/Lantern/film.mkv", 90*time.Minute)
		if !errors.Is(err, mediatool.ErrTailUndecided) {
			t.Errorf("DecodeTail on storage that never answers = %v, want ErrTailUndecided", err)
		}
	})
}

// stuckRunner never answers before its context ends.
type stuckRunner struct{ fakeRunner }

func (*stuckRunner) Run(ctx context.Context, _ string, _ ...string) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
