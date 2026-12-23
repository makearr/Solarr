package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/measure"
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

// recorderMeter feeds the real recorder, and lets a long read cross into the next minute as a slow share does.
type recorderMeter struct {
	rec   *measure.Recorder
	clock *clock.Fake
	slow  bool
}

func (m *recorderMeter) Latency(_ string, d time.Duration) {
	m.rec.Latency(measure.Disk, "/media/root", d)
}
func (m *recorderMeter) Transfer(_ string, n int64, d time.Duration) {
	if !m.slow {
		m.slow = true
		m.clock.Advance(70 * time.Second)
	}
	m.rec.Transfer(measure.Disk, "/media/root", n, d)
}

func TestMeasureRoot_AReadThatCrossesAMinuteStillGivesThroughput(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	memory := fsx.NewMem(fake)
	if err := memory.MkdirAll("/media/root/dir", 0o755); err != nil {
		t.Fatal(err)
	}
	big, err := memory.Create("/media/root/dir/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := big.Write(make([]byte, 70<<20)); err != nil {
		t.Fatal(err)
	}
	_ = big.Close()
	recorder := measure.New(fake)
	manager := &DiskManager{FS: fsx.NewMetered(memory, fake, &recorderMeter{rec: recorder, clock: fake})}
	if err := manager.measureRoot(t.Context(), "/media/root"); err != nil {
		t.Fatal(err)
	}
	stats := recorder.Snapshot()
	if len(stats) != 1 || stats[0].BytesPerSec <= 0 {
		t.Errorf("stats = %+v, want bytes_per_sec above zero after a measurement", stats)
	}
}

// slowRead moves the fake clock by a second on the first chunk read, so the read has a duration of its own.
type slowRead struct {
	clock *clock.Fake
	moved bool
}

func (m *slowRead) Latency(string, time.Duration) {}
func (m *slowRead) Transfer(string, int64, time.Duration) {
	if !m.moved {
		m.moved = true
		m.clock.Advance(4 * time.Second)
	}
}

func TestMeasureRoot_ALargeFileFourLevelsDeepGivesTheReadsOwnSpeed(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	memory := fsx.NewMem(fake)
	for index := range 25 {
		if err := memory.MkdirAll(fmt.Sprintf("/media/root/d%02d", index), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := memory.MkdirAll("/media/root/z/album/disc", 0o755); err != nil {
		t.Fatal(err)
	}
	big, err := memory.Create("/media/root/z/album/disc/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := big.Write(make([]byte, 70<<20)); err != nil {
		t.Fatal(err)
	}
	_ = big.Close()
	recorder := measure.New(fake)
	manager := &DiskManager{
		FS: fsx.NewMetered(memory, fake, &slowRead{clock: fake}), Clock: fake,
		Sample: func(path string, bytes int64, d time.Duration) { recorder.Sample(measure.Disk, path, bytes, d) },
	}
	if err := manager.measureRoot(t.Context(), "/media/root"); err != nil {
		t.Fatal(err)
	}
	stats := recorder.Snapshot()
	if want := float64(64<<20) / 4; len(stats) != 1 || stats[0].BytesPerSec != want {
		t.Errorf("stats = %+v, want %v bytes per second: the read's bytes over its own duration", stats, want)
	}
}
