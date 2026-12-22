package library_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// A name's claims are recorded for a file that has none, and never over what its grab recorded.
func TestNameReleasesFillOnlyFilesWithoutARecord(t *testing.T) {
	opened, _ := newLibrary(t)
	physical := library.NewPhysical(opened)
	registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "a/named.mkv", SizeBytes: 1, QuickHash: "a"},
		{RelPath: "a/grabbed.mkv", SizeBytes: 2, QuickHash: "b"},
		{RelPath: "a/plain.mkv", SizeBytes: 3, QuickHash: "c"},
	})
	if err != nil {
		t.Fatal(err)
	}
	grabbed := registered[1].MediaObjectID
	if err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertMediaObjectRelease(ctx, librarydb.UpsertMediaObjectReleaseParams{MediaObjectID: grabbed, ReleaseTitle: "Grabbed", Source: "bluray", Revision: 1, GrabbedAt: 5})
	}); err != nil {
		t.Fatal(err)
	}
	asked := 0
	read := func(relPath string) (library.NameRelease, bool) {
		asked++
		return library.NameRelease{Title: relPath, Source: "webdl", Group: "GRP", Revision: 2}, relPath != "a/plain.mkv"
	}
	count, err := physical.RecordNameReleases(t.Context(), 1, read)
	if err != nil || count != 1 || asked != 2 {
		t.Fatalf("recorded %d of %d asked, %v; want 1 of 2", count, asked, err)
	}
	row := func(id int64) (title string, revision, fromName int64) {
		t.Helper()
		if err := opened.Read().QueryRowContext(t.Context(), "SELECT release_title, revision, from_name FROM media_object_release WHERE media_object_id = ?", id).
			Scan(&title, &revision, &fromName); err != nil {
			t.Fatal(err)
		}
		return title, revision, fromName
	}
	if title, revision, fromName := row(registered[0].MediaObjectID); title != "a/named.mkv" || revision != 2 || fromName != 1 {
		t.Errorf("named = %q rev %d from_name %d", title, revision, fromName)
	}
	if title, _, fromName := row(grabbed); title != "Grabbed" || fromName != 0 {
		t.Errorf("grabbed = %q from_name %d, want the grab untouched", title, fromName)
	}
	// A later grab of the same file takes the name's record over.
	if err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertMediaObjectRelease(ctx, librarydb.UpsertMediaObjectReleaseParams{MediaObjectID: registered[0].MediaObjectID, ReleaseTitle: "Later", Revision: 1, GrabbedAt: 9})
	}); err != nil {
		t.Fatal(err)
	}
	if title, _, fromName := row(registered[0].MediaObjectID); title != "Later" || fromName != 0 {
		t.Errorf("after a grab = %q from_name %d, want Later 0", title, fromName)
	}
}
