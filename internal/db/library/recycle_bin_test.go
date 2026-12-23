package library_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// putTestFile writes content at path, creating its full parent chain --
// unlike the package's own writeFile, which only ever creates flat files
// directly under /media and cannot support recycle bin's own nested
// <root>/recycle-bin/<date>/ layout.
func putTestFile(t *testing.T, fsys *fsx.Mem, path string, content []byte) {
	t.Helper()
	if err := fsys.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll for %q: %v", path, err)
	}
	file, err := fsys.Create(path)
	if err != nil {
		t.Fatalf("Create(%q): %v", path, err)
	}
	if _, err := file.Write(content); err != nil {
		t.Fatalf("Write(%q): %v", path, err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close(%q): %v", path, err)
	}
}

func TestRecycleBinPut_MovesFileAndRecordsIt(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)

	putTestFile(t, fsys, "/media/root/track.flac", []byte("audio bytes"))

	entry, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/track.flac",
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if entry.SizeBytes != int64(len("audio bytes")) {
		t.Errorf("SizeBytes = %d, want %d", entry.SizeBytes, len("audio bytes"))
	}
	if entry.Reason != library.ReasonJunk {
		t.Errorf("Reason = %q, want %q", entry.Reason, library.ReasonJunk)
	}
	wantExpiry := fake.Now().Add(168 * time.Hour).Unix()
	if entry.ExpiresAt != wantExpiry {
		t.Errorf("ExpiresAt = %d, want %d", entry.ExpiresAt, wantExpiry)
	}

	if _, err := fsys.Stat("/media/root/track.flac"); err == nil {
		t.Error("original path still exists after Put")
	}
	if _, err := fsys.Stat(entry.RecycledPath); err != nil {
		t.Errorf("recycle bin path %q does not exist: %v", entry.RecycledPath, err)
	}

	got, err := q.Get(t.Context(), entry.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != entry {
		t.Errorf("Get = %+v, want %+v", got, entry)
	}
}

func TestRecycleBin_CrossDeviceCopiesVerifiesAndUnlinks(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	fsys.SetRenameSupported(false)
	q := library.NewRecycleBin(opened, fsys, fake)

	putTestFile(t, fsys, "/media/root/track.flac", []byte("audio bytes"))

	entry, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/track.flac",
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, statErr := fsys.Stat("/media/root/track.flac"); statErr == nil {
		t.Error("original file still exists after a cross-device Put")
	}
	if got := readTestFile(t, fsys, entry.RecycledPath); got != "audio bytes" {
		t.Errorf("recycled content = %q, want %q", got, "audio bytes")
	}

	if _, err := q.Restore(t.Context(), entry.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := readTestFile(t, fsys, "/media/root/track.flac"); got != "audio bytes" {
		t.Errorf("restored content = %q, want %q", got, "audio bytes")
	}
	if _, statErr := fsys.Stat(entry.RecycledPath); statErr == nil {
		t.Error("recycle bin copy still exists after a cross-device Restore")
	}
}

func readTestFile(t *testing.T, fsys *fsx.Mem, path string) string {
	t.Helper()
	file, err := fsys.Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(file)
	if err != nil {
		t.Fatalf("Read(%q): %v", path, err)
	}
	return string(content)
}

func TestRecycleBinRestore_PutsFileBackAndMarksRow(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)

	putTestFile(t, fsys, "/media/root/track.flac", []byte("audio bytes"))
	entry, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/track.flac",
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	restored, err := q.Restore(t.Context(), entry.ID)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.RestoredAt == nil {
		t.Fatal("RestoredAt is nil after Restore")
	}

	if _, err := fsys.Stat("/media/root/track.flac"); err != nil {
		t.Errorf("original path missing after Restore: %v", err)
	}
	if _, err := fsys.Stat(entry.RecycledPath); err == nil {
		t.Error("recycle bin path still exists after Restore")
	}

	if _, err := q.Restore(t.Context(), entry.ID); !errors.Is(err, library.ErrAlreadyRestored) {
		t.Errorf("second Restore error = %v, want ErrAlreadyRestored", err)
	}
}

func TestRecycleBinRestore_RefusesWhenOriginalPathIsOccupied(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)

	putTestFile(t, fsys, "/media/root/track.flac", []byte("audio bytes"))
	entry, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/track.flac",
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Something else now occupies the original path -- a real upgrade landing
	// there, in the shape this guards against.
	putTestFile(t, fsys, "/media/root/track.flac", []byte("a different file entirely"))

	if _, err := q.Restore(t.Context(), entry.ID); !errors.Is(err, library.ErrRestoreConflict) {
		t.Fatalf("Restore error = %v, want ErrRestoreConflict", err)
	}
	content, err := fsys.Open("/media/root/track.flac")
	if err != nil {
		t.Fatalf("open occupying file: %v", err)
	}
	buf := make([]byte, 64)
	n, _ := content.Read(buf)
	if string(buf[:n]) != "a different file entirely" {
		t.Error("the occupying file was overwritten by a refused restore")
	}
}

func TestRecycleBinPurge_RemovesBytesAndRow(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)

	putTestFile(t, fsys, "/media/root/track.flac", []byte("audio bytes"))
	entry, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/track.flac",
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	if err := q.Purge(t.Context(), entry.ID); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if _, err := fsys.Stat(entry.RecycledPath); err == nil {
		t.Error("recycle bin path still exists after Purge")
	}
	if _, err := q.Get(t.Context(), entry.ID); err == nil {
		t.Error("row still exists after Purge")
	}
}

func TestRecycleBinSweep_PurgesExpiredEntries(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)

	putTestFile(t, fsys, "/media/root/a.flac", []byte("aaaa"))
	putTestFile(t, fsys, "/media/root/b.flac", []byte("bbbb"))

	shortLived, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/a.flac",
		Reason: library.ReasonJunk, Retain: 1 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put a: %v", err)
	}
	longLived, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/b.flac", RootFolderID: int64Ptr(7),
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put b: %v", err)
	}

	fake.Advance(2 * time.Hour)

	result, err := q.Sweep(t.Context(), library.RecycleBinConfig{}, nil, nil)
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if result.Purged != 1 || result.BytesFreed != 4 {
		t.Errorf("Sweep result = %+v, want Purged=1 BytesFreed=4", result)
	}
	if _, err := q.Get(t.Context(), shortLived.ID); err == nil {
		t.Error("expired entry still exists after Sweep")
	}
	if _, err := q.Get(t.Context(), longLived.ID); err != nil {
		t.Error("unexpired entry was purged by Sweep")
	}
}

func TestRecycleBinSweep_EvictsOldestFirstOverARootsByteBudget(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)

	putTestFile(t, fsys, "/media/root/a.flac", []byte("aaaa"))
	fake.Advance(time.Minute)
	putTestFile(t, fsys, "/media/root/b.flac", []byte("bbbb"))

	oldest, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/a.flac", RootFolderID: int64Ptr(7),
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put a: %v", err)
	}
	newest, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/b.flac", RootFolderID: int64Ptr(7),
		Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put b: %v", err)
	}

	// Both entries total 8 bytes; a 4-byte budget must evict exactly the
	// older one and leave the newer one alone.
	result, err := q.Sweep(t.Context(), library.RecycleBinConfig{MaxBytes: 4}, nil, []int64{7})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if result.Purged != 1 || result.BytesFreed != 4 {
		t.Errorf("Sweep result = %+v, want Purged=1 BytesFreed=4", result)
	}
	if _, err := q.Get(t.Context(), oldest.ID); err == nil {
		t.Error("oldest entry survived a byte-budget sweep")
	}
	if _, err := q.Get(t.Context(), newest.ID); err != nil {
		t.Error("newest entry was evicted before the oldest one")
	}
}

func TestRecycleBinSweep_EvictsOverPerRootPercentBudget(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)

	rootID := int64(1)
	putTestFile(t, fsys, "/media/root/a.flac", []byte("aaaaaaaaaa")) // 10 bytes

	entry, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/a.flac",
		RootFolderID: &rootID, Reason: library.ReasonJunk, Retain: 168 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	// 10 bytes held against a 1000-byte root at a 0.5% budget (5 bytes) is over.
	capacity := func(id int64) (int64, bool) {
		if id == rootID {
			return 1000, true
		}
		return 0, false
	}
	result, err := q.Sweep(t.Context(), library.RecycleBinConfig{MaxPercentOfRoot: 0.5}, capacity, []int64{rootID})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if result.Purged != 1 {
		t.Errorf("Purged = %d, want 1", result.Purged)
	}
	if _, err := q.Get(t.Context(), entry.ID); err == nil {
		t.Error("entry survived a per-root-budget sweep")
	}
}

func TestRecycleBinSweep_EmptiesARootsBinUntilItHasItsMinimumFreeSpace(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)
	rootID := int64(1)
	var entries []library.Entry
	for _, name := range []string{"a", "b", "c"} {
		putTestFile(t, fsys, "/media/root/"+name+".flac", []byte("0123456789"))
		entry, err := q.Put(t.Context(), library.PutRequest{
			RootPath: "/media/root", OriginalPath: "/media/root/" + name + ".flac",
			RootFolderID: &rootID, Reason: library.ReasonJunk, Retain: 168 * time.Hour,
		})
		if err != nil {
			t.Fatalf("Put: %v", err)
		}
		entries = append(entries, entry)
		fake.Advance(time.Minute)
	}
	// 100 bytes free of 1000 and a floor of 5%, 50: freeing the oldest two (20 bytes) is not enough, three (30) is not either; 100 is
	// already above 50, so nothing goes.
	free := func(int64) (int64, int64, bool) { return 100, 1000, true }
	result, err := q.Sweep(t.Context(), library.RecycleBinConfig{MinFreePercent: 5, Free: free}, nil, []int64{rootID})
	if err != nil || result.Purged != 0 {
		t.Fatalf("with enough free space: purged %d, %v; want nothing", result.Purged, err)
	}
	// A floor of 125 bytes needs 25 more: the oldest three entries (30 bytes) go, oldest first.
	result, err = q.Sweep(t.Context(), library.RecycleBinConfig{MinFreeBytes: 125, Free: free}, nil, []int64{rootID})
	if err != nil || result.Purged != 3 || result.BytesFreed != 30 {
		t.Fatalf("below the floor: purged %d freed %d, %v; want 3 and 30", result.Purged, result.BytesFreed, err)
	}
	if _, err := q.Get(t.Context(), entries[0].ID); err == nil {
		t.Error("the oldest entry survived")
	}
}

// A library's "Delete empty folders": the album folder goes, the artist folder that still holds
// another album stays, and so does the root.
func TestRecycleBinPut_RemovesTheFoldersItEmptied(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)
	putTestFile(t, fsys, "/media/root/Heka/Zanuvode/03.flac", []byte("audio"))
	putTestFile(t, fsys, "/media/root/Heka/Detisisu Binip/01.flac", []byte("audio"))
	putTestFile(t, fsys, "/media/root/Solo/Only/01.flac", []byte("audio"))

	for _, original := range []string{"/media/root/Heka/Zanuvode/03.flac", "/media/root/Solo/Only/01.flac"} {
		if _, err := q.Put(t.Context(), library.PutRequest{
			RootPath: "/media/root", OriginalPath: original, Reason: library.ReasonUserDelete,
			Retain: time.Hour, RemoveEmptyFolders: true,
		}); err != nil {
			t.Fatalf("Put(%s): %v", original, err)
		}
	}
	for folder, wantExists := range map[string]bool{
		"/media/root/Heka/Zanuvode": false, "/media/root/Heka": true, "/media/root/Solo": false, "/media/root": true,
	} {
		_, err := fsys.Stat(folder)
		if exists := err == nil; exists != wantExists {
			t.Errorf("%s exists = %v, want %v", folder, exists, wantExists)
		}
	}
}

func TestRecycleBinEmpty_RemovesEveryEntryAndListShowsThemNewestFirst(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)
	for _, name := range []string{"a.flac", "b.flac", "c.flac"} {
		putTestFile(t, fsys, "/media/root/"+name, []byte("bytes"))
		if _, err := q.Put(t.Context(), library.PutRequest{
			RootPath: "/media/root", OriginalPath: "/media/root/" + name, Reason: library.ReasonJunk, Retain: 168 * time.Hour,
		}); err != nil {
			t.Fatalf("Put: %v", err)
		}
		fake.Advance(time.Minute)
	}
	entries, total, bytes, err := q.List(t.Context())
	if err != nil || len(entries) != 3 || total != 3 || bytes != 15 || entries[0].OriginalPath != "/media/root/c.flac" {
		t.Fatalf("List = %+v, %d, %d, %v", entries, total, bytes, err)
	}
	result, err := q.Empty(t.Context())
	if err != nil || result.Purged != 3 || result.BytesFreed != 15 || len(result.Errors) != 0 {
		t.Fatalf("Empty = %+v, %v", result, err)
	}
	if entries, total, _, _ = q.List(t.Context()); len(entries) != 0 || total != 0 {
		t.Errorf("after Empty: %+v, %d", entries, total)
	}
}

// refusingRename is a filesystem whose rename always fails, as a full or read-only destination does.
type refusingRename struct{ *fsx.Mem }

func (refusingRename) Rename(string, string) error { return errors.New("read-only file system") }

func TestRecycleBinPut_AFailedMoveLeavesNoRow(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	mem := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, refusingRename{mem}, fake)
	putTestFile(t, mem, "/media/root/track.flac", []byte("audio bytes"))

	if _, err := q.Put(t.Context(), library.PutRequest{
		RootPath: "/media/root", OriginalPath: "/media/root/track.flac", Reason: library.ReasonJunk, Retain: time.Hour,
	}); err == nil {
		t.Fatal("Put succeeded although the move failed")
	}
	if _, count, _, err := q.List(t.Context()); err != nil || count != 0 {
		t.Errorf("rows after a failed move = %d (%v), want 0", count, err)
	}
	if got := readTestFile(t, mem, "/media/root/track.flac"); got != "audio bytes" {
		t.Errorf("original = %q, want it untouched", got)
	}
}

// Files named alike by design (cover.jpg) are recycled by the hundred in one revert: each gets its own name, none is
// overwritten, even from two recyclers at once (REC-1).
func TestRecycleBinPut_ManySameNamedFilesAndConcurrentRecyclersKeepEveryFile(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)
	const albums = 250
	for index := range albums {
		putTestFile(t, fsys, fmt.Sprintf("/media/root/album%03d/cover.jpg", index), fmt.Appendf(nil, "bytes %d", index))
	}
	var group sync.WaitGroup
	paths := make([]string, albums)
	failures := make(chan error, albums)
	for worker := range 2 {
		group.Go(func() {
			for index := worker; index < albums; index += 2 {
				entry, err := q.Put(t.Context(), library.PutRequest{
					RootPath: "/media/root", OriginalPath: fmt.Sprintf("/media/root/album%03d/cover.jpg", index),
					Reason: library.ReasonReplaced, Retain: time.Hour,
				})
				if err != nil {
					failures <- err
					return
				}
				paths[index] = entry.RecycledPath
			}
		})
	}
	group.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Put: %v", err)
	}
	seen := map[string]bool{}
	for index, path := range paths {
		if seen[path] {
			t.Fatalf("recycled path %q handed out twice", path)
		}
		seen[path] = true
		file, err := fsys.Open(path)
		if err != nil {
			t.Fatalf("open %q: %v", path, err)
		}
		got, _ := io.ReadAll(file)
		_ = file.Close()
		if string(got) != fmt.Sprintf("bytes %d", index) {
			t.Fatalf("%q holds %q, want the bytes of album %d", path, got, index)
		}
	}
}

func TestRecycleBinPut_ALongNameKeepsItsExtensionAndFits(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)
	long := strings.Repeat("x", 250) + ".flac"
	putTestFile(t, fsys, "/media/root/"+long, []byte("a"))
	entry, err := q.Put(t.Context(), library.PutRequest{RootPath: "/media/root", OriginalPath: "/media/root/" + long, Reason: library.ReasonJunk, Retain: time.Hour})
	if err != nil || len(filepath.Base(entry.RecycledPath)) > 255 || !strings.HasSuffix(entry.RecycledPath, ".flac") {
		t.Fatalf("entry = %+v, %v; want a name under 255 bytes ending .flac", entry.RecycledPath, err)
	}
}

// failingRemove is a file system that cannot delete one named file.
type failingRemove struct {
	fsx.FS
	path string
}

func (f failingRemove) Remove(path string) error {
	if path == f.path {
		return errors.New("permission denied")
	}
	return f.FS.Remove(path)
}

// One entry that cannot be deleted does not switch the size limits off (REC-2).
func TestRecycleBinSweep_AnEntryThatWillNotPurgeDoesNotStopTheBudget(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	mem := fsx.NewMem(fake)
	plain := library.NewRecycleBin(opened, mem, fake)
	var entries []library.Entry
	for _, name := range []string{"a", "b", "c"} {
		putTestFile(t, mem, "/media/root/"+name+".flac", []byte("xxxx"))
		fake.Advance(time.Minute)
		entry, err := plain.Put(t.Context(), library.PutRequest{RootPath: "/media/root", RootFolderID: int64Ptr(7), OriginalPath: "/media/root/" + name + ".flac", Reason: library.ReasonJunk, Retain: 168 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry)
	}
	stuck := library.NewRecycleBin(opened, failingRemove{FS: mem, path: entries[0].RecycledPath}, fake)

	result, err := stuck.Sweep(t.Context(), library.RecycleBinConfig{MaxBytes: 4}, nil, []int64{7})
	if err != nil {
		t.Fatal(err)
	}
	if result.Purged != 2 || len(result.Errors) != 1 {
		t.Fatalf("result = %+v, want the two behind the stuck oldest purged and one error reported", result)
	}
	if _, err := plain.Get(t.Context(), entries[0].ID); err != nil {
		t.Errorf("the entry that could not be purged lost its row: %v", err)
	}
}

// A root that is not mounted answers 'no such file' for everything; its entries keep their rows and files (REC-2).
func TestRecycleBin_AnOfflineRootsEntriesAreNeitherPurgedNorForgotten(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	online := true
	q := library.NewRecycleBin(opened, fsys, fake).WithOnline(func(int64) bool { return online })
	putTestFile(t, fsys, "/media/root/a.flac", []byte("xxxx"))
	rootID := int64(1)
	entry, err := q.Put(t.Context(), library.PutRequest{RootPath: "/media/root", OriginalPath: "/media/root/a.flac", RootFolderID: &rootID, Reason: library.ReasonJunk, Retain: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	online = false
	missing := library.PutRequest{RootPath: "/media/root", OriginalPath: "/media/root/b.flac", RootFolderID: &rootID, Reason: library.ReasonJunk, Retain: time.Hour}
	if _, err := q.Put(t.Context(), missing); !errors.Is(err, library.ErrRootOffline) || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Put = %v, want ErrRootOffline and never 'already gone'", err)
	}
	if _, err := q.Restore(t.Context(), entry.ID); !errors.Is(err, library.ErrRootOffline) {
		t.Errorf("Restore = %v, want ErrRootOffline", err)
	}
	fake.Advance(2 * time.Hour)
	result, err := q.Sweep(t.Context(), library.RecycleBinConfig{}, nil, nil)
	if err != nil || result.Purged != 0 || len(result.Errors) != 0 {
		t.Fatalf("sweep = %+v, %v; want the expired entry of an offline root left alone and no error", result, err)
	}
	if err := q.Purge(t.Context(), entry.ID); !errors.Is(err, library.ErrRootOffline) {
		t.Errorf("Purge = %v, want ErrRootOffline", err)
	}
	if _, err := q.Get(t.Context(), entry.ID); err != nil {
		t.Errorf("row gone: %v", err)
	}
	if _, err := fsys.Stat(entry.RecycledPath); err != nil {
		t.Errorf("file gone: %v", err)
	}
}

func int64Ptr(value int64) *int64 { return &value }

func TestRecycleBinSweep_TakesItsDisksTurnForEachEntryItPurges(t *testing.T) {
	opened, _ := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	q := library.NewRecycleBin(opened, fsys, fake)
	for _, name := range []string{"a.flac", "b.flac"} {
		putTestFile(t, fsys, "/media/root/"+name, []byte("aaaa"))
		if _, err := q.Put(t.Context(), library.PutRequest{
			RootPath: "/media/root", OriginalPath: "/media/root/" + name, Reason: library.ReasonJunk, Retain: time.Hour,
		}); err != nil {
			t.Fatal(err)
		}
	}
	fake.Advance(2 * time.Hour)
	turns := 0
	result, err := q.Sweep(t.Context(), library.RecycleBinConfig{
		OnDisk: func(_ context.Context, paths []string, fn func() error) error {
			if len(paths) != 1 {
				t.Errorf("a turn on paths %v, want one", paths)
			}
			turns++
			return fn()
		},
	}, nil, nil)
	if err != nil || result.Purged != 2 || turns != 2 {
		t.Errorf("Sweep = %+v, %v with %d turns; want two purged in two turns", result, err, turns)
	}
}
