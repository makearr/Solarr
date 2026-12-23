// Package fswatch reports changes inside watched directories through inotify. A watch covers one directory, not its
// subdirectories, so a caller that wants a tree adds each directory itself and sees how many watches that costs.
package fswatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// ErrLimit means the host's inotify watch limit is used up.
var ErrLimit = errors.New("fswatch: the host's inotify watch limit is reached")

// Event is one change under a watched directory; Overflow means events were lost and every watch is in doubt.
type Event struct {
	Dir      string
	Name     string
	IsDir    bool
	Created  bool // a file or directory appeared (created or moved in)
	Removed  bool // a file or directory went (deleted or moved out)
	Overflow bool
}

// eventBuffer is how many events queue before more are dropped; one extra slot is kept for the overflow marker.
const eventBuffer = 1024

const watchMask = syscall.IN_CREATE | syscall.IN_CLOSE_WRITE | syscall.IN_DELETE | syscall.IN_MOVED_FROM |
	syscall.IN_MOVED_TO | syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF | syscall.IN_ONLYDIR

// Watcher is one inotify instance.
type Watcher struct {
	file *os.File
	// fd is kept beside file: File.Fd would switch it to blocking, and Close could then not end the reader.
	fd     int
	events chan Event

	mu     sync.Mutex
	byPath map[string]int
	byID   map[int]string
	closed bool
}

// New opens an inotify instance and starts reading it.
func New() (*Watcher, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("fswatch: init inotify: %w", err)
	}
	w := &Watcher{
		file: os.NewFile(uintptr(fd), "inotify"), fd: fd, events: make(chan Event, eventBuffer+1),
		byPath: map[string]int{}, byID: map[int]string{},
	}
	go w.read()
	return w, nil
}

// Events delivers what happened; it is closed after Close. A reader that falls behind loses events, which is then
// reported as one Overflow.
func (w *Watcher) Events() <-chan Event { return w.events }

// Add watches a directory; watching one already watched is not an error.
func (w *Watcher) Add(dir string) error {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return os.ErrClosed
	}
	if _, watched := w.byPath[dir]; watched {
		return nil
	}
	id, err := syscall.InotifyAddWatch(w.fd, dir, watchMask)
	if errors.Is(err, syscall.ENOSPC) {
		return ErrLimit
	}
	if err != nil {
		return fmt.Errorf("fswatch: watch %s: %w", dir, err)
	}
	if old, reused := w.byID[id]; reused && old != dir {
		delete(w.byPath, old)
	}
	w.byPath[dir], w.byID[id] = id, dir
	return nil
}

// Remove stops watching a directory.
func (w *Watcher) Remove(dir string) {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	defer w.mu.Unlock()
	if id, watched := w.byPath[dir]; watched && !w.closed {
		_, _ = syscall.InotifyRmWatch(w.fd, uint32(id))
		delete(w.byPath, dir)
		delete(w.byID, id)
	}
}

// RemoveTree stops watching a directory and everything below it, which inotify would otherwise keep reporting under
// the old name after a rename.
func (w *Watcher) RemoveTree(dir string) {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for watched, id := range w.byPath {
		if watched == dir || strings.HasPrefix(watched, dir+"/") {
			_, _ = syscall.InotifyRmWatch(w.fd, uint32(id))
			delete(w.byPath, watched)
			delete(w.byID, id)
		}
	}
}

// Watching says whether a directory is watched.
func (w *Watcher) Watching(dir string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, watched := w.byPath[filepath.Clean(dir)]
	return watched
}

// Count is how many directories are watched.
func (w *Watcher) Count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.byPath)
}

// Close stops watching and closes Events.
func (w *Watcher) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	defer w.mu.Unlock()
	w.closed = true
	return w.file.Close()
}

func (w *Watcher) read() {
	defer close(w.events)
	buffer := make([]byte, 64*1024)
	for {
		n, err := w.file.Read(buffer)
		if err != nil {
			return
		}
		for offset := 0; offset+syscall.SizeofInotifyEvent <= n; {
			raw := (*syscall.InotifyEvent)(unsafe.Pointer(&buffer[offset]))
			name := ""
			if raw.Len > 0 {
				bytes := buffer[offset+syscall.SizeofInotifyEvent : offset+syscall.SizeofInotifyEvent+int(raw.Len)]
				for i, b := range bytes {
					if b == 0 {
						bytes = bytes[:i]
						break
					}
				}
				name = string(bytes)
			}
			offset += syscall.SizeofInotifyEvent + int(raw.Len)
			w.deliver(raw, name)
		}
	}
}

func (w *Watcher) deliver(raw *syscall.InotifyEvent, name string) {
	if raw.Mask&syscall.IN_Q_OVERFLOW != 0 {
		w.send(Event{Overflow: true})
		return
	}
	w.mu.Lock()
	dir, known := w.byID[int(raw.Wd)]
	if raw.Mask&syscall.IN_IGNORED != 0 {
		delete(w.byID, int(raw.Wd))
		delete(w.byPath, dir)
	}
	w.mu.Unlock()
	if !known || raw.Mask&syscall.IN_IGNORED != 0 {
		return
	}
	w.send(Event{
		Dir: dir, Name: name, IsDir: raw.Mask&syscall.IN_ISDIR != 0,
		Created: raw.Mask&(syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0,
		Removed: raw.Mask&(syscall.IN_DELETE|syscall.IN_MOVED_FROM|syscall.IN_DELETE_SELF|syscall.IN_MOVE_SELF) != 0,
	})
}

// send is called from the read goroutine only. Normal events never take the last slot, so a dropped event can always
// leave one Overflow marker behind and the consumer is told to resync even when it was far behind.
func (w *Watcher) send(event Event) {
	if !event.Overflow && len(w.events) < eventBuffer {
		w.events <- event
		return
	}
	select {
	case w.events <- Event{Overflow: true}:
	default:
	}
}
