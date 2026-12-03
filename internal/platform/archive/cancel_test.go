package archive

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// cancelAfterFirstRead cancels while the entry is still being copied.
type cancelAfterFirstRead struct {
	cancel context.CancelFunc
	reads  int
}

func (r *cancelAfterFirstRead) Read(p []byte) (int, error) {
	r.reads++
	if r.reads == 2 {
		r.cancel()
	}
	if r.reads > 1000 {
		return 0, io.EOF
	}
	return copy(p, make([]byte, min(len(p), 1024))), nil
}

func TestExtractEntry_StopsMidEntryOnCancelAndRemovesTheFile(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/dest", 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	b := newBudget(fsys, "/src.zip", 1<<20, DefaultLimits())
	b.ctx = ctx
	src := &cancelAfterFirstRead{cancel: cancel}
	err := extractEntry(fsys, "/dest", "big.bin", false, src, b)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if src.reads > 10 {
		t.Errorf("copy kept reading %d times after the cancel", src.reads)
	}
	if _, err := fsys.Lstat("/dest/big.bin"); err == nil {
		t.Error("the interrupted entry was left behind")
	}
}
