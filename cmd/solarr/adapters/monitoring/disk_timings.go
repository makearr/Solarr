package monitoring

import (
	"context"
	"errors"
	"path"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/iogate"
)

const (
	// timingDirectories is how many directory reads (each with a stat) one root's measurement makes.
	timingDirectories = 20
	// timingReadBytes bounds the one sequential read that gives a root its throughput.
	timingReadBytes = 64 << 20
	// timingMinFile is the smallest file worth reading for throughput.
	timingMinFile = 4 << 20
	timingChunk   = 1 << 20
)

// measuringTimings keeps two measurements from running side by side: the disks are measured one at a time.
var measuringTimings sync.Mutex

// MeasureTimings starts the measurement as a background job (a NAS with many roots takes minutes); one already
// running is the same measurement.
func (a *DiskManager) MeasureTimings(ctx context.Context) error {
	if a.StartTimings == nil {
		return a.RunTimings(ctx)
	}
	return a.StartTimings(ctx)
}

// TimingsMeasuring says whether a measurement is running.
func (a *DiskManager) TimingsMeasuring() bool { return a.measuring.Load() }

// RunTimings reads each root folder once, one root after another: 20 directory reads with stats, then one
// sequential read of at most 64 MiB from a large file. The filesystem it reads through is the metered one, so the
// calls land in the same timings the work itself fills, and each root's baseline is seeded from them.
func (a *DiskManager) RunTimings(ctx context.Context) error {
	measuringTimings.Lock()
	defer measuringTimings.Unlock()
	a.measuring.Store(true)
	defer a.measuring.Store(false)
	var errs []error
	for _, root := range a.Cache.Snapshot().RootFolders() {
		if !root.Online {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		measure := func() error { return a.measureRoot(ctx, root.Path) }
		var err error
		if a.Turns != nil {
			err = iogate.OnDisk(iogate.WithTurns(ctx, a.Turns), "disk.measure", []string{root.Path}, measure)
		} else {
			err = measure()
		}
		if err != nil {
			errs = append(errs, err)
		}
		if a.Seed != nil {
			a.Seed(root.Path)
		}
	}
	return errors.Join(errs...)
}

// timingDescent bounds the untimed listings that go on looking for a large file once the timed reads are done.
const timingDescent = 200

// measureRoot walks the root breadth first for its directory reads, then depth first for a file worth reading (a deep
// tree never shows one in the first listings), and reads the largest it met.
func (a *DiskManager) measureRoot(ctx context.Context, root string) error {
	queue := []string{root}
	var largest string
	var largestSize int64
	look := func(directory string) ([]string, error) {
		entries, err := a.FS.ReadDir(directory)
		if err != nil {
			return nil, nil //nolint:nilerr // an unreadable directory is skipped
		}
		if _, err := a.FS.Stat(directory); err != nil {
			return nil, nil //nolint:nilerr // an unreadable directory is skipped
		}
		var subdirectories []string
		for index, entry := range entries {
			child := path.Join(directory, entry.Name)
			if entry.IsDir {
				subdirectories = append(subdirectories, child)
				continue
			}
			// A few files a directory are enough to find a big one without a stat of every file.
			if index >= 8 {
				continue
			}
			if info, err := a.FS.Stat(child); err == nil && info.Size > largestSize {
				largest, largestSize = child, info.Size
			}
		}
		return subdirectories, ctx.Err()
	}
	for read := 0; read < timingDirectories && len(queue) > 0; read++ {
		subdirectories, err := look(queue[0])
		if err != nil {
			return err
		}
		queue = append(queue[1:], subdirectories...)
	}
	for listed := 0; listed < timingDescent && len(queue) > 0 && largestSize < timingReadBytes; listed++ {
		directory := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		subdirectories, err := look(directory)
		if err != nil {
			return err
		}
		queue = append(queue, subdirectories...)
	}
	if largest == "" || largestSize < timingMinFile {
		return nil
	}
	return a.readSequentially(ctx, root, largest)
}

func (a *DiskManager) readSequentially(ctx context.Context, root, file string) error {
	opened, err := a.FS.Open(file)
	if err != nil {
		return nil
	}
	defer func() { _ = opened.Close() }()
	buffer := make([]byte, timingChunk)
	var total int64
	started := a.now()
	for total < timingReadBytes {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := opened.Read(buffer)
		total += int64(n)
		if err != nil {
			break
		}
	}
	if total > 0 && a.Sample != nil && a.Clock != nil {
		a.Sample(root, total, a.Clock.Now().Sub(started))
	}
	return nil
}

func (a *DiskManager) now() time.Time {
	if a.Clock == nil {
		return time.Time{}
	}
	return a.Clock.Now()
}
