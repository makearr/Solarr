package journaltest

import (
	"bytes"
	"errors"
	"hash/maphash"
	"io"
	"io/fs"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// stop is what a process killed at one moment leaves behind: its disk and its database files.
type stop struct {
	disk     *fsx.Mem
	database []byte
	log      []byte
}

// recorder keeps a stop from before every change of the disk and every database write while it is recording. A store
// reads its clock ahead of each write, so the clock marks those.
type recorder struct {
	t    testing.TB
	disk *fsx.Mem
	path string

	mutex     sync.Mutex
	recording bool
	changes   int
	seen      map[[2]uint64]bool
	seed      maphash.Seed
	stops     []stop
	// reached is told of each new stop by its position, while recording.
	reached func(position int)
}

func newRecorder(t testing.TB, disk *fsx.Mem, path string) *recorder {
	return &recorder{t: t, disk: disk, path: path, seen: map[[2]uint64]bool{}, seed: maphash.MakeSeed()}
}

// during records the stops of run, the one after its last change included.
func (r *recorder) during(run func()) []stop {
	r.mutex.Lock()
	r.recording = true
	r.mutex.Unlock()
	run()
	r.point()
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.recording = false
	stops := r.stops
	r.stops = nil
	return stops
}

func (r *recorder) point() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if !r.recording {
		return
	}
	log := readFile(r.t, r.path+"-wal")
	key := [2]uint64{uint64(r.changes), maphash.Bytes(r.seed, log)}
	if r.seen[key] {
		return
	}
	r.seen[key] = true
	r.stops = append(r.stops, stop{disk: r.disk.Clone(clock.NewFake(now)), database: readFile(r.t, r.path), log: log})
	if r.reached != nil {
		r.reached(len(r.stops) - 1)
	}
}

// change is a point, then one change of the disk.
func (r *recorder) change(apply func() error) error {
	r.point()
	r.mutex.Lock()
	r.changes++
	r.mutex.Unlock()
	return apply()
}

func readFile(t testing.TB, path string) []byte {
	file, err := fsx.NewOS().Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Errorf("read %s: %v", path, err)
		return nil
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(file)
	if err != nil {
		t.Errorf("read %s: %v", path, err)
	}
	return content
}

func writeFile(t testing.TB, fsys fsx.FS, path string, content []byte) {
	t.Helper()
	file, err := fsys.Create(path)
	if err == nil {
		_, err = io.Copy(file, bytes.NewReader(content))
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// markedClock is the process's clock; its disk has its own, or reading the time would clone a locked disk.
type markedClock struct {
	*clock.Fake
	recorder *recorder
}

func (c markedClock) Now() time.Time {
	c.recorder.point()
	return c.Fake.Now()
}

// recordedFS is the process's disk.
type recordedFS struct {
	*fsx.Mem
	recorder *recorder
}

type recordedWriter struct {
	io.WriteCloser
	recorder *recorder
}

// Write arrives in two halves, so a stop meets a half-written file.
func (w recordedWriter) Write(content []byte) (int, error) {
	written := 0
	for _, part := range [][]byte{content[:len(content)/2], content[len(content)/2:]} {
		if err := w.recorder.change(func() error {
			count, err := w.WriteCloser.Write(part)
			written += count
			return err
		}); err != nil {
			return written, err
		}
	}
	return written, nil
}

func (f recordedFS) Create(path string) (writer io.WriteCloser, err error) {
	err = f.recorder.change(func() error {
		writer, err = f.Mem.Create(path)
		return err
	})
	return recordedWriter{writer, f.recorder}, err
}

func (f recordedFS) MkdirAll(path string, perm fs.FileMode) error {
	return f.recorder.change(func() error { return f.Mem.MkdirAll(path, perm) })
}

func (f recordedFS) Rename(from, to string) error {
	return f.recorder.change(func() error { return f.Mem.Rename(from, to) })
}

func (f recordedFS) Remove(path string) error {
	return f.recorder.change(func() error { return f.Mem.Remove(path) })
}

func (f recordedFS) Link(from, to string) error {
	return f.recorder.change(func() error { return f.Mem.Link(from, to) })
}

func (f recordedFS) Symlink(from, to string) error {
	return f.recorder.change(func() error { return f.Mem.Symlink(from, to) })
}

func (f recordedFS) Reflink(from, to string) error {
	return f.recorder.change(func() error { return f.Mem.Reflink(from, to) })
}

func (f recordedFS) Chtimes(path string, modTime time.Time) error {
	return f.recorder.change(func() error { return f.Mem.Chtimes(path, modTime) })
}
