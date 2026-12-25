package transcoder

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// growing is a share that shows a written file's size only after some looks.
type growing struct {
	fsx.FS
	sizes []int64
}

func (g *growing) Stat(string) (fsx.FileInfo, error) {
	size := g.sizes[0]
	if len(g.sizes) > 1 {
		g.sizes = g.sizes[1:]
	}
	return fsx.FileInfo{Size: size}, nil
}

// passing is a clock on which a sleep is over at once.
type passing struct {
	clock.Clock
	slept time.Duration
}

func (p *passing) Sleep(_ context.Context, d time.Duration) error {
	p.slept += d
	return nil
}

func TestAwaitSize_WaitsForTheStatedSizeAndGivesUp(t *testing.T) {
	wall := &passing{}
	service := &Service{FS: &growing{sizes: []int64{0, 40, 100}}, Clock: wall}
	if err := service.awaitSize(t.Context(), "out", 100, nil); err != nil || wall.slept != 2*outputPoll {
		t.Errorf("late size: %v after %v", err, wall.slept)
	}
	wall = &passing{}
	service = &Service{FS: &growing{sizes: []int64{40}}, Clock: wall}
	if err := service.awaitSize(t.Context(), "out", 100, nil); !errors.Is(err, ErrOutputIncomplete) || wall.slept != outputWait {
		t.Errorf("never whole: %v after %v", err, wall.slept)
	}
}
