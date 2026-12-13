package adapters

import (
	"fmt"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// countingMeter is the metered filesystem's meter: it counts what a measurement did.
type countingMeter struct {
	latencies int
	bytes     int64
}

func (c *countingMeter) Latency(string, time.Duration)               { c.latencies++ }
func (c *countingMeter) Transfer(_ string, n int64, _ time.Duration) { c.bytes += n }

func TestMeasureRoot_ReadsTwentyDirectoriesThenOneLargeFileUpToTheCap(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	memory := fsx.NewMem(fake)
	for index := range 30 {
		if err := memory.MkdirAll(fmt.Sprintf("/media/root/dir%02d", index), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	big, err := memory.Create("/media/root/dir00/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := big.Write(make([]byte, 70<<20)); err != nil {
		t.Fatal(err)
	}
	_ = big.Close()

	meter := &countingMeter{}
	manager := &DiskManager{FS: fsx.NewMetered(memory, fake, meter)}
	if err := manager.measureRoot(t.Context(), "/media/root"); err != nil {
		t.Fatal(err)
	}
	if meter.bytes != timingReadBytes {
		t.Errorf("bytes read = %d, want the cap of %d from a 70 MiB file", meter.bytes, timingReadBytes)
	}
	// 20 directory reads, each with a stat of the directory, plus the stats of file entries met.
	if meter.latencies < 2*timingDirectories {
		t.Errorf("latencies recorded = %d, want at least %d (a read and a stat per directory)", meter.latencies, 2*timingDirectories)
	}
}
