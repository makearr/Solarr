package artwork

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPixelBudgetHoldsAPictureUntilItFits(t *testing.T) {
	budget := newPixelBudget(100)
	first, err := budget.take(t.Context(), 60)
	if err != nil {
		t.Fatal(err)
	}
	taken := make(chan func())
	go func() {
		release, err := budget.take(context.Background(), 60)
		if err != nil {
			t.Error(err)
		}
		taken <- release
	}()
	select {
	case <-taken:
		t.Fatal("120 pixels were let into a budget of 100")
	case <-time.After(50 * time.Millisecond):
	}
	first()
	select {
	case second := <-taken:
		second()
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting picture was not let in after the release")
	}

	// One picture above the whole budget runs alone rather than never.
	release, err := budget.take(t.Context(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := budget.take(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("take beside it = %v, want the deadline", err)
	}
	release()
	if used := budget.used.Load(); used != 0 {
		t.Errorf("used = %d after every release", used)
	}
}

func TestProcessWaitsForThePixelBudget(t *testing.T) {
	release, err := decodeBudget.take(t.Context(), maxDecodePixels)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// A 1x1 PNG.
	source := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x00\x00\x00\x00:~\x9bU\x00\x00\x00\nIDATx\x9cc\xf8\x0f\x00\x01\x01\x01\x00\x1b\xb6\xeeV\x00\x00\x00\x00IEND\xaeB`\x82")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := Process(ctx, source); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Process with the budget spent = %v, want the deadline", err)
	}
	if _, err := ProcessCropped(ctx, source, &Crop{Width: 1, Height: 1}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ProcessCropped with the budget spent = %v, want the deadline", err)
	}
}
