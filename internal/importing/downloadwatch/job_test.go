package downloadwatch_test

import (
	"context"
	"log/slog"
	"path"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/downloadwatch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

type folders []settings.DownloadFolder

func (f folders) DownloadFolders(context.Context) ([]settings.DownloadFolder, error) { return f, nil }

type sessions map[string]bool

func (s sessions) HasSessionFor(_ context.Context, source string) (bool, error) {
	return s[source], nil
}

func write(t *testing.T, fsys *fsx.Mem, file string) {
	t.Helper()
	if err := fsys.MkdirAll(path.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := fsys.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("audio"))
	_ = w.Close()
}

// Only a settled entry that was never imported is taken: a download still being written, one
// imported before, and a hidden temp file are all left alone. A loose file counts when it holds media or opens an archive.
func TestRun_ImportsEachSettledEntryOnce(t *testing.T) {
	fake := clock.NewFake(time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC))
	fsys := fsx.NewMem(fake)
	write(t, fsys, "/downloads/Settled Album/01.flac")
	write(t, fsys, "/downloads/Imported Before/01.flac")
	write(t, fsys, "/other/Hinted Album/01.flac")
	for _, loose := range []string{"Loose Film.mkv", "Loose Film.de.srt", "notes.txt", "Pack.part1.rar", "Pack.part2.rar"} {
		write(t, fsys, "/other/"+loose)
	}
	write(t, fsys, "/nowhere/An Album/01.flac")
	write(t, fsys, "/any/Some Film.mkv")
	// Settled long ago and still not finished: a stalled client's entry waits.
	write(t, fsys, "/downloads/Stalled Album/01.flac")
	write(t, fsys, "/downloads/Stalled Album/02.flac.part")
	fake.Advance(15 * time.Minute)
	write(t, fsys, "/downloads/Still Writing/01.flac")
	write(t, fsys, "/downloads/.incomplete/part.flac")
	write(t, fsys, "/unwatched/Album/01.flac")
	fake.Advance(time.Minute)

	first, hint, off := int64(7), int64(3), false
	var enqueued []importjob.Payload
	job := downloadwatch.NewJob(downloadwatch.Config{
		Folders: folders{
			{Path: "/downloads", Watch: true, Readable: true, CategoryID: &first},
			{Path: "/other", Watch: true, Readable: true, CategoryID: &hint, TransferLadder: []string{"copy"}},
			{Path: "/nowhere", Watch: true, Readable: true},
			{Path: "/any", Watch: true, Readable: true, CategoryID: &first, BestMatch: true, AddUnknown: &off, Monitor: "all"},
			{Path: "/unwatched", Watch: false, Readable: true},
		},
		FS: fsys, Sessions: sessions{"/downloads/Imported Before": true},
		Enqueue: func(_ context.Context, payload importjob.Payload) error {
			enqueued = append(enqueued, payload)
			return nil
		},
		Clock: fake, Settle: downloadwatch.DefaultSettle, Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}

	sort.Slice(enqueued, func(i, j int) bool { return enqueued[i].SourcePath < enqueued[j].SourcePath })
	// The folder that names no library is left alone rather than imported into a guessed one.
	named, hinted := int64(7), hint
	want := []importjob.Payload{
		{SourcePath: "/any/Some Film.mkv", Origin: "watched", BestMatch: true, AddUnknown: &off, Monitor: "all"},
		{SourcePath: "/downloads/Settled Album", Origin: "watched", CategoryID: &named},
		{SourcePath: "/other/Hinted Album", Origin: "watched", CategoryID: &hinted, TransferLadder: []string{"copy"}},
		{SourcePath: "/other/Loose Film.mkv", Origin: "watched", CategoryID: &hinted, TransferLadder: []string{"copy"}},
		{SourcePath: "/other/Pack.part1.rar", Origin: "watched", CategoryID: &hinted, TransferLadder: []string{"copy"}},
	}
	if !reflect.DeepEqual(enqueued, want) {
		t.Errorf("enqueued %+v\nwant     %+v", enqueued, want)
	}
}

// A client's own download is copied or linked, never moved, to the library it fits, once, and only when it has settled.
func TestRun_ImportsClientDownloadsWithoutMovingThem(t *testing.T) {
	fake := clock.NewFake(time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC))
	fsys := fsx.NewMem(fake)
	write(t, fsys, "/client/Ready/01.flac")
	write(t, fsys, "/client/Seen/01.flac")
	fake.Advance(15 * time.Minute)
	write(t, fsys, "/client/Fresh/01.flac")
	var enqueued []importjob.Payload
	job := downloadwatch.NewJob(downloadwatch.Config{
		Folders: folders{}, FS: fsys, Sessions: sessions{"/client/Seen": true},
		Foreign: func(context.Context) ([]downloadwatch.Finished, error) {
			return []downloadwatch.Finished{{Path: "/client/Ready"}, {Path: "/client/Seen"}, {Path: "/client/Fresh"}, {Path: "/client/Gone"}}, nil
		},
		Enqueue: func(_ context.Context, payload importjob.Payload) error {
			enqueued = append(enqueued, payload)
			return nil
		},
		Clock: fake, Settle: downloadwatch.DefaultSettle, Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	want := []importjob.Payload{{SourcePath: "/client/Ready", Origin: "client", BestMatch: true, TransferLadder: []string{"reflink", "hardlink", "copy"}}}
	if !reflect.DeepEqual(enqueued, want) {
		t.Errorf("enqueued %+v\nwant     %+v", enqueued, want)
	}
}
