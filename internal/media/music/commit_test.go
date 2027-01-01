package music_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/migrations"
)

const (
	commitSourceRoot        = "/downloads/inbox"
	commitDestRoot          = "/library"
	commitDestRootEmptier   = "/library2"
	commitCategoryID        = 3
	commitDestRootID        = 5
	commitDestRootEmptierID = 6
)

// fakePlacementRoots is music.PlacementRoots over a fixed map, standing in
// for the settings.Cache snapshot a real process asks fresh.
type fakePlacementRoots struct {
	roots         map[int64]settings.RootFolder
	categoryRoots []settings.CategoryRoot
}

func (f *fakePlacementRoots) RootFolder(id int64) (settings.RootFolder, bool) {
	root, found := f.roots[id]
	return root, found
}

func (*fakePlacementRoots) RootStrategy(int64) string                { return settings.RootStrategyMostFreeSpace }
func (f *fakePlacementRoots) CategoryRoots() []settings.CategoryRoot { return f.categoryRoots }

// fakePlacementAffinity is music.PlacementAffinity over an in-memory map,
// standing in for settings.Cache's own placement_affinity table (which
// *settings.Cache satisfies directly in production, no adapter needed).
type fakePlacementAffinity struct {
	byKey map[string]int64
}

func newFakePlacementAffinity() *fakePlacementAffinity {
	return &fakePlacementAffinity{byKey: map[string]int64{}}
}

func (f *fakePlacementAffinity) PlacementAffinity(_ context.Context, categoryID int64, affinityKey string) (int64, bool, error) {
	id, found := f.byKey[fmt.Sprintf("%d/%s", categoryID, affinityKey)]
	return id, found, nil
}

func (*fakePlacementAffinity) PlacementCounts(context.Context, int64) (map[int64]int64, error) {
	return nil, nil
}
func (f *fakePlacementAffinity) SetPlacementAffinity(_ context.Context, categoryID int64, affinityKey string, rootFolderID, _ int64) error {
	f.byKey[fmt.Sprintf("%d/%s", categoryID, affinityKey)] = rootFolderID
	return nil
}

// newCommitterEnv builds a real (temp file) library.db and an in-memory
// filesystem -- the setup every CommitUnit test shares regardless of how
// many destination roots it wires up.
func newCommitterEnv(t *testing.T) (*store.Store, *fsx.Mem, *clock.Fake) {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}

	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })

	owner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll(commitSourceRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := fsys.MkdirAll(commitDestRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	return opened, fsys, fake
}

// newCommitter builds a Committer with one destination root accepting
// placements for commitCategoryID -- the same shape newConsumerWithDiscovery
// already uses for scan-time discovery, since CommitUnit shares
// DiscoverWanted with it.
func newCommitter(t *testing.T, accepts bool) (music.Committer, *store.Store, *fsx.Mem) {
	return newCommitterRenaming(t, accepts, nil)
}

// newCommitterRenaming is newCommitter with the rename-on-import switch
// under a test's control; nil means the shipped default (rename).
func newCommitterRenaming(
	t *testing.T, accepts bool, rename music.RenameOnImport,
) (music.Committer, *store.Store, *fsx.Mem) {
	return newCommitterWith(t, accepts, func(config *music.CommitterConfig) { config.RenameOnImport = rename })
}

// newCommitterWith is newCommitter with configure applied to the config before it is built.
func newCommitterWith(
	t *testing.T, accepts bool, configure func(*music.CommitterConfig),
) (music.Committer, *store.Store, *fsx.Mem) {
	t.Helper()
	opened, fsys, fake := newCommitterEnv(t)

	desired := library.NewDesired(opened)
	people := library.NewPeople(opened)
	plentyFree := int64(1 << 30)
	roots := &fakePlacementRoots{
		roots: map[int64]settings.RootFolder{
			commitDestRootID: {
				ID: commitDestRootID, Path: commitDestRoot, Online: true, Writable: true,
				FreeBytes: &plentyFree, TotalBytes: &plentyFree,
			},
		},
	}
	if accepts {
		roots.categoryRoots = []settings.CategoryRoot{{CategoryID: commitCategoryID, RootFolderID: commitDestRootID, AcceptsNew: true}}
	}

	config := music.CommitterConfig{
		FS: fsys, Roots: roots, Affinity: newFakePlacementAffinity(),
		Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened),
		Desired: &desired,
		Categories: fakeCategories{
			commitCategoryID: {ID: commitCategoryID, MonitorDiscovered: settings.MonitorDiscoveredMonitored},
		},
		Clock: fake, DefaultProfileID: 42, People: &people,
	}
	configure(&config)
	return music.NewCommitter(config), opened, fsys
}

// newCommitterTwoRoots builds a Committer with two destination roots
// accepting placements for commitCategoryID, the second holding more free
// space than the first -- so most_free_space strategy prefers the second
// root absent any affinity. Returns the roots fake itself so a test can
// flip which root looks emptier between two CommitUnit calls, telling
// "affinity kept it on the first root" apart from "most_free_space happened
// to pick it anyway".
func newCommitterTwoRoots(t *testing.T) (music.Committer, *store.Store, *fsx.Mem, *fakePlacementRoots) {
	t.Helper()
	opened, fsys, fake := newCommitterEnv(t)
	if err := fsys.MkdirAll(commitDestRootEmptier, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	desired := library.NewDesired(opened)
	fuller := int64(1 << 20)
	emptier := int64(1 << 30)
	roots := &fakePlacementRoots{
		roots: map[int64]settings.RootFolder{
			commitDestRootID: {
				ID: commitDestRootID, Path: commitDestRoot, Online: true, Writable: true,
				FreeBytes: &fuller, TotalBytes: &fuller,
			},
			commitDestRootEmptierID: {
				ID: commitDestRootEmptierID, Path: commitDestRootEmptier, Online: true, Writable: true,
				FreeBytes: &emptier, TotalBytes: &emptier,
			},
		},
		categoryRoots: []settings.CategoryRoot{
			{CategoryID: commitCategoryID, RootFolderID: commitDestRootID, AcceptsNew: true},
			{CategoryID: commitCategoryID, RootFolderID: commitDestRootEmptierID, AcceptsNew: true},
		},
	}

	committer := music.NewCommitter(music.CommitterConfig{
		FS: fsys, Roots: roots, Affinity: newFakePlacementAffinity(),
		Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened),
		Desired: &desired,
		Categories: fakeCategories{
			commitCategoryID: {ID: commitCategoryID, MonitorDiscovered: settings.MonitorDiscoveredMonitored},
		},
		Clock: fake, DefaultProfileID: 42,
	})
	return committer, opened, fsys, roots
}

func writeCommitSourceFile(t *testing.T, fsys *fsx.Mem, relPath string, content []byte) {
	t.Helper()
	absolute := path.Join(commitSourceRoot, relPath)
	if err := fsys.MkdirAll(path.Dir(absolute), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	file, err := fsys.Create(absolute)
	if err != nil {
		t.Fatalf("Create(%q): %v", absolute, err)
	}
	if _, err := file.Write(content); err != nil {
		t.Fatalf("Write(%q): %v", absolute, err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close(%q): %v", absolute, err)
	}
}

func readAt(t *testing.T, fsys *fsx.Mem, absolutePath string) string {
	t.Helper()
	f, err := fsys.Open(absolutePath)
	if err != nil {
		t.Fatalf("Open(%q): %v", absolutePath, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("ReadAll(%q): %v", absolutePath, err)
	}
	return string(data)
}

func testUnit(directory string, files []inspect.File) inspect.Unit {
	return inspect.Unit{Directory: directory, Media: files}
}

func TestCommitUnit_PlacesFilesRegistersAndDiscoversWithoutTouchingTheSource(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)

	track1 := []byte("airbag bytes")
	track2 := []byte("subterranean bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/01 Sesoge.flac", track1)
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/02 Cufobekezepo Fusatebu Conat.flac", track2)

	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track1))},
		{RelPath: "Katupoken/KI Pecezinu/02 Cufobekezepo Fusatebu Conat.flac", SizeBytes: int64(len(track2))},
	})
	probes := []mediatool.Probe{
		{
			Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac"),
			Tags: mediatool.Tags{
				"album": "KI Pecezinu", "albumartist": "Katupoken", "date": "1997-06-16",
				"tracknumber": "1", "title": "Sesoge",
			},
		},
		{
			Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/02 Cufobekezepo Fusatebu Conat.flac"),
			Tags: mediatool.Tags{
				"album": "KI Pecezinu", "albumartist": "Katupoken", "date": "1997-06-16",
				"tracknumber": "2", "title": "Cufobekezepo Fusatebu Conat",
			},
		},
	}
	tags := music.UnitTagSourceFor(commitSourceRoot, probes)
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	if !placed.WorkCreated {
		t.Error("WorkCreated = false, want true for a brand new work")
	}
	if placed.WorkID == 0 {
		t.Error("WorkID = 0, want a real id")
	}
	if len(placed.MediaObjectIDs) != 2 {
		t.Fatalf("len(MediaObjectIDs) = %d, want 2", len(placed.MediaObjectIDs))
	}
	// Every placed file is the work's, so a rescan that cannot recognise one leaves it (2026-09-29).
	var linked int
	if err := opened.Read().QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM work_file WHERE work_id = ?", placed.WorkID).Scan(&linked); err != nil || linked != 2 {
		t.Errorf("files linked to the work = %d (%v), want both", linked, err)
	}

	// The source must be untouched -- PlaceOne never deletes or renames it.
	if readAt(t, fsys, path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac")) != string(track1) {
		t.Error("source file 1 was modified or removed by CommitUnit")
	}
	if readAt(t, fsys, path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/02 Cufobekezepo Fusatebu Conat.flac")) != string(track2) {
		t.Error("source file 2 was modified or removed by CommitUnit")
	}

	physical := library.NewPhysical(opened)
	wantContent := map[int64]string{placed.MediaObjectIDs[0]: string(track1), placed.MediaObjectIDs[1]: string(track2)}
	for _, mediaObjectID := range placed.MediaObjectIDs {
		exists, err := physical.Exists(t.Context(), mediaObjectID)
		if err != nil || !exists {
			t.Fatalf("media object %d does not exist: err=%v", mediaObjectID, err)
		}
		paths, err := physical.PathsForObject(t.Context(), mediaObjectID)
		if err != nil {
			t.Fatalf("PathsForObject(%d): %v", mediaObjectID, err)
		}
		if len(paths) != 1 {
			t.Fatalf("media object %d has %d paths, want 1", mediaObjectID, len(paths))
		}
		if paths[0].RootFolderID != commitDestRootID {
			t.Errorf("media object %d placed on root %d, want %d", mediaObjectID, paths[0].RootFolderID, commitDestRootID)
		}
		destAbs := path.Join(commitDestRoot, paths[0].RelPath)
		if got := readAt(t, fsys, destAbs); got != wantContent[mediaObjectID] {
			t.Errorf("placed file %q content = %q, want %q", destAbs, got, wantContent[mediaObjectID])
		}
	}

	work, err := librarydb.New(opened.Read()).GetWorkByExternalID(t.Context(), librarydb.GetWorkByExternalIDParams{
		Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID,
	})
	if err != nil {
		t.Fatalf("GetWorkByExternalID: %v", err)
	}
	if work.ID != placed.WorkID || work.CanonicalTitle != "KI Pecezinu" {
		t.Errorf("work = %+v, want id %d and title %q", work, placed.WorkID, "KI Pecezinu")
	}

	items, err := librarydb.New(opened.Read()).ListDesiredItemsForWork(t.Context(), work.ID)
	if err != nil {
		t.Fatalf("ListDesiredItemsForWork: %v", err)
	}
	if len(items) != 1 || items[0].SatisfactionKind != "SET" || items[0].CategoryID != commitCategoryID {
		t.Errorf("desired items = %+v, want one SET item in category %d", items, commitCategoryID)
	}
}

// TestCommitUnit_RecordsPathWarningsForALongRenderedPath is the total-path-
// limit warning threaded all the way from naming.RenderPath through
// importRelPath to Placed.PathWarnings, keyed by the MediaObjectID
// RegisterBatch assigns -- the one CommitUnit test that exercises this,
// since every other fixture here uses ordinarily-sized names.
func TestCommitUnit_RecordsPathWarningsForALongRenderedPath(t *testing.T) {
	committer, _, fsys := newCommitter(t, true)

	track := []byte("bytes")
	longAlbum := strings.Repeat("A Very Long Album Title Indeed ", 10)
	writeCommitSourceFile(t, fsys, "Katupoken/"+longAlbum+"/01 Sesoge.flac", track)

	unit := testUnit("Katupoken/"+longAlbum, []inspect.File{
		{RelPath: "Katupoken/" + longAlbum + "/01 Sesoge.flac", SizeBytes: int64(len(track))},
	})
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/"+longAlbum+"/01 Sesoge.flac"),
		Tags: mediatool.Tags{
			"album": longAlbum, "albumartist": "Katupoken", "date": "1997-06-16",
			"tracknumber": "1", "title": "Sesoge",
		},
	}}
	tags := music.UnitTagSourceFor(commitSourceRoot, probes)
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	if len(placed.MediaObjectIDs) != 1 {
		t.Fatalf("len(MediaObjectIDs) = %d, want 1", len(placed.MediaObjectIDs))
	}
	warnings := placed.PathWarnings[placed.MediaObjectIDs[0]]
	if len(warnings) != 1 {
		t.Fatalf("PathWarnings[%d] = %v, want exactly one path-length warning", placed.MediaObjectIDs[0], warnings)
	}
}

// ADR-53 part 2 / todo 4.15's import gate: a hash already in blocked_content
// must never reach the library, and per that ADR's own text ("nothing about
// a blocked file reaches the library -- nothing has to be undone") the
// check must run before mover.PlaceOne, not after -- so this also proves no
// bytes ever landed at the destination, not just that no media_object row
// was created.
func TestCommitUnit_RefusesBlockedContent(t *testing.T) {
	opened, fsys, fake := newCommitterEnv(t)
	track := []byte("this is a known fake")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/01 Sesoge.flac", track)

	quickHash, err := library.QuickHash(fsys, path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac"), int64(len(track)))
	if err != nil {
		t.Fatalf("QuickHash: %v", err)
	}
	blockedContent := library.NewBlockedContentStore(opened)
	if _, err := blockedContent.Create(t.Context(), library.NewBlock{
		QuickHash: quickHash, SizeBytes: int64(len(track)), Reason: library.BlockReasonFake,
		Source: library.BlockSourceUser, CreatedAt: fake.Now().Unix(),
	}); err != nil {
		t.Fatalf("Create block: %v", err)
	}

	plentyFree := int64(1 << 30)
	roots := &fakePlacementRoots{
		roots: map[int64]settings.RootFolder{
			commitDestRootID: {ID: commitDestRootID, Path: commitDestRoot, Online: true, Writable: true, FreeBytes: &plentyFree, TotalBytes: &plentyFree},
		},
		categoryRoots: []settings.CategoryRoot{{CategoryID: commitCategoryID, RootFolderID: commitDestRootID, AcceptsNew: true}},
	}
	desired := library.NewDesired(opened)
	committer := music.NewCommitter(music.CommitterConfig{
		FS: fsys, Roots: roots, Affinity: newFakePlacementAffinity(),
		Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened), Desired: &desired,
		Categories: fakeCategories{
			commitCategoryID: {ID: commitCategoryID, MonitorDiscovered: settings.MonitorDiscoveredMonitored},
		},
		BlockedContent: blockedContent, Clock: fake, DefaultProfileID: 42,
	})

	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track))},
	})
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac"),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "tracknumber": "1"},
	}}
	tags := music.UnitTagSourceFor(commitSourceRoot, probes)
	best := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	_, err = committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
	if !errors.Is(err, music.ErrBlockedContent) {
		t.Fatalf("CommitUnit error = %v, want ErrBlockedContent", err)
	}

	if _, err := fsys.Open(path.Join(commitDestRoot, "Katupoken", "KI Pecezinu", "01 Sesoge.flac")); err == nil {
		t.Error("a blocked file was placed at its destination path")
	}
	if _, err := fsys.Open(path.Join(commitDestRoot, "Katupoken")); err == nil {
		t.Error("a blocked unit's own artist directory was created at all")
	}
}

// A second unit resolving to the same external id must match the existing
// work rather than creating a second one -- WorkCreated must say so, since
// a later revert must never delete a work another unit (or this same one,
// on a second file) still depends on.
func TestCommitUnit_MatchesAnExistingWorkOnASecondUnit(t *testing.T) {
	committer, _, fsys := newCommitter(t, true)
	track := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/01 Sesoge.flac", track)
	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track))},
	})
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac"),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": "Katupoken", "tracknumber": "1", "title": "Sesoge"},
	}}
	tags := music.UnitTagSourceFor(commitSourceRoot, probes)
	best := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	first, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
	if err != nil {
		t.Fatalf("first CommitUnit: %v", err)
	}
	if !first.WorkCreated {
		t.Fatal("first commit: WorkCreated = false, want true")
	}

	track2 := []byte("subterranean bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/02 Cufobekezepo Fusatebu Conat.flac", track2)
	unit2 := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/02 Cufobekezepo Fusatebu Conat.flac", SizeBytes: int64(len(track2))},
	})
	probes2 := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/02 Cufobekezepo Fusatebu Conat.flac"),
		Tags: mediatool.Tags{
			"album": "KI Pecezinu", "albumartist": "Katupoken", "tracknumber": "2",
			"title": "Cufobekezepo Fusatebu Conat",
		},
	}}
	tags2 := music.UnitTagSourceFor(commitSourceRoot, probes2)

	second, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit2, best, tags2, commitCategoryID)
	if err != nil {
		t.Fatalf("second CommitUnit: %v", err)
	}
	if second.WorkCreated {
		t.Error("second commit: WorkCreated = true, want false (must match the existing work)")
	}
	if second.WorkID != first.WorkID {
		t.Errorf("second commit resolved to work %d, want %d", second.WorkID, first.WorkID)
	}
}

// A download tagged "HEKA" lands in the album the library already knows, named as MusicBrainz names it.
func TestCommitUnit_NamesAKnownAlbumCanonicallyNotByItsTags(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	at := time.Unix(1_700_000_000, 0)
	workIDs, err := library.NewIdentity(opened).ResolveWorks(t.Context(), at, []library.WorkLink{{
		Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 1,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Zanuvode", SortTitle: "Zanuvode"},
	}})
	if err != nil {
		t.Fatalf("ResolveWorks: %v", err)
	}
	people := library.NewPeople(opened)
	personID, err := people.ResolvePerson(t.Context(), at, library.PersonLink{
		Provider: "musicbrainz:artist", ExternalID: "heka", Person: library.PersonIdentity{Name: "Heka"},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}
	if err := people.AddLeadCredit(t.Context(), workIDs[0], personID, music.CreditRoleArtist); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}

	track := []byte("pihudoc zaze bytes")
	writeCommitSourceFile(t, fsys, "HEKA-WATERMARK/03-pihudoc_zaze.flac", track)
	unit := testUnit("HEKA-WATERMARK", []inspect.File{
		{RelPath: "HEKA-WATERMARK/03-pihudoc_zaze.flac", SizeBytes: int64(len(track))},
	})
	tags := music.UnitTagSourceFor(commitSourceRoot, []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "HEKA-WATERMARK/03-pihudoc_zaze.flac"),
		Tags: mediatool.Tags{"album": "WATERMARK", "artist": "HEKA", "date": "1988", "tracknumber": "3", "title": "Pihudoc Zaze"},
	}})
	best := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	paths, err := library.NewPhysical(opened).PathsForObject(t.Context(), placed.MediaObjectIDs[0])
	if err != nil {
		t.Fatalf("PathsForObject: %v", err)
	}
	if want := "Heka/Zanuvode (1988)/Heka - 03 - Pihudoc Zaze.flac"; len(paths) != 1 || paths[0].RelPath != want {
		t.Errorf("placed at %+v, want %q", paths, want)
	}
}

func TestCommitUnit_NoRootAcceptsThisCategory(t *testing.T) {
	committer, _, fsys := newCommitter(t, false) // no CategoryRoot attached at all
	track := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/01 Sesoge.flac", track)
	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track))},
	})
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac"),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "tracknumber": "1"},
	}}
	tags := music.UnitTagSourceFor(commitSourceRoot, probes)
	best := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	_, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
	if !errors.Is(err, music.ErrNoPlacement) {
		t.Fatalf("CommitUnit error = %v, want ErrNoPlacement", err)
	}
}

func TestCommitUnit_RefusesAnIdentificationWithNoExternalID(t *testing.T) {
	committer, _, fsys := newCommitter(t, true)
	track := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/01 Sesoge.flac", track)
	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track))},
	})
	tags := music.UnitTagSourceFor(commitSourceRoot, nil)

	_, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, model.Identification{Confidence: 0.95}, tags, commitCategoryID)
	if err == nil {
		t.Fatal("CommitUnit succeeded with no ExternalID on the identification")
	}
}

// Section 11.7: "affinity keeps an artist or series on one disk once
// placed". Two Katupoken units, two separate works (different external
// ids), one root with far more free space than the other -- without
// affinity, most_free_space would send the second unit to the emptier root.
// It must not: the first commit's own placement.Resolve call establishes the
// artist's affinity, and the second commit must read and honour it.
func TestCommitUnit_ReusesArtistPlacementAffinityAcrossUnits(t *testing.T) {
	committer, opened, fsys, roots := newCommitterTwoRoots(t)
	physical := library.NewPhysical(opened)

	track1 := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/01 Sesoge.flac", track1)
	unit1 := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track1))},
	})
	probes1 := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac"),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": "Katupoken", "tracknumber": "1", "title": "Sesoge"},
	}}
	tags1 := music.UnitTagSourceFor(commitSourceRoot, probes1)
	best1 := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}
	first, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit1, best1, tags1, commitCategoryID)
	if err != nil {
		t.Fatalf("first CommitUnit: %v", err)
	}
	firstPaths, err := physical.PathsForObject(t.Context(), first.MediaObjectIDs[0])
	if err != nil || len(firstPaths) != 1 {
		t.Fatalf("PathsForObject: paths=%+v err=%v", firstPaths, err)
	}
	firstRoot := firstPaths[0].RootFolderID
	if firstRoot != commitDestRootEmptierID {
		t.Fatalf("first commit landed on root %d, want the emptier root %d (most_free_space, no affinity recorded yet)",
			firstRoot, commitDestRootEmptierID)
	}

	// Flip which root looks emptier before the second commit -- swap only the
	// free/total byte counts, keeping each entry's own ID and Path, so
	// without affinity most_free_space would now send it to
	// commitDestRootID instead.
	rootA, rootB := roots.roots[commitDestRootID], roots.roots[commitDestRootEmptierID]
	rootA.FreeBytes, rootB.FreeBytes = rootB.FreeBytes, rootA.FreeBytes
	rootA.TotalBytes, rootB.TotalBytes = rootB.TotalBytes, rootA.TotalBytes
	roots.roots[commitDestRootID] = rootA
	roots.roots[commitDestRootEmptierID] = rootB

	track2 := []byte("zor a bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/Zor A/01 Everything In Its Right Place.flac", track2)
	unit2 := testUnit("Katupoken/Zor A", []inspect.File{
		{RelPath: "Katupoken/Zor A/01 Everything In Its Right Place.flac", SizeBytes: int64(len(track2))},
	})
	probes2 := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/Zor A/01 Everything In Its Right Place.flac"),
		Tags: mediatool.Tags{
			"album": "Zor A", "albumartist": "Katupoken", "tracknumber": "1",
			"title": "Everything In Its Right Place",
		},
	}}
	tags2 := music.UnitTagSourceFor(commitSourceRoot, probes2)
	best2 := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{
			Provider: "musicbrainz:release-group", ExternalID: "e95d13c9-1eee-4c20-8a57-9fcea3e3e696", Confidence: 0.95,
		},
	}
	second, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit2, best2, tags2, commitCategoryID)
	if err != nil {
		t.Fatalf("second CommitUnit: %v", err)
	}
	if !second.WorkCreated {
		t.Fatal("second commit: WorkCreated = false, want true (a different release)")
	}
	secondPaths, err := physical.PathsForObject(t.Context(), second.MediaObjectIDs[0])
	if err != nil || len(secondPaths) != 1 {
		t.Fatalf("PathsForObject: paths=%+v err=%v", secondPaths, err)
	}
	if secondPaths[0].RootFolderID != firstRoot {
		t.Errorf("second commit landed on root %d, want %d (the same root artist affinity already chose)",
			secondPaths[0].RootFolderID, firstRoot)
	}
}

// A 3-disc set numbered per disc would put three "06" files in one folder, and the release
// album matching chose must be the edition, not one enrichment picks again from tags alone.
func TestCommitMatchedUnit_UsesTheMatchedReleaseAndDiscPrefixedNames(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	discOne := []byte("hivu zeb bytes")
	discTwo := []byte("ces the sele bytes")
	writeCommitSourceFile(t, fsys, "Raferasom/101-hivu_zeb.flac", discOne)
	writeCommitSourceFile(t, fsys, "Raferasom/306-ces_the_sele.flac", discTwo)

	unit := testUnit("Raferasom", []inspect.File{
		{RelPath: "Raferasom/101-hivu_zeb.flac", SizeBytes: int64(len(discOne))},
		{RelPath: "Raferasom/306-ces_the_sele.flac", SizeBytes: int64(len(discTwo))},
	})
	// The real rip's own tags: a per-disc track number and no disc tag at all.
	probes := []mediatool.Probe{
		{Path: path.Join(commitSourceRoot, "Raferasom/101-hivu_zeb.flac"), Tags: mediatool.Tags{
			"album": "Greatest Hits", "artist": "Raferasom", "date": "2023", "tracknumber": "1", "title": "Hivu Zeb"}},
		{Path: path.Join(commitSourceRoot, "Raferasom/306-ces_the_sele.flac"), Tags: mediatool.Tags{
			"album": "Greatest Hits", "artist": "Raferasom", "date": "2023", "tracknumber": "6", "title": "Ces the Sele"}},
	}
	tags := music.UnitTagSourceFor(commitSourceRoot, probes)
	best := model.Identification{
		Strategy: "parse", Confidence: 0.68,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.68},
	}
	matched := &music.AlbumPlacement{
		ReleaseMBID: "release-of-greatest-hits", DiscCount: 3,
		Tracks: map[string]music.ReleaseTrack{
			"Raferasom/101-hivu_zeb.flac":     {Disc: 1, Position: 1, Title: "Hivu Zeb"},
			"Raferasom/306-ces_the_sele.flac": {Disc: 3, Position: 6, Title: "Ces the Sele"},
		},
	}

	// A download folder's own order overrides the configured one for this unit.
	placed, err := committer.CommitMatchedUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID,
		matched, []string{"copy"}, "", "")
	if err != nil {
		t.Fatalf("CommitMatchedUnit: %v", err)
	}
	for _, method := range placed.TransferMethods {
		if method != mover.PlaceCopy {
			t.Errorf("placed by %q, want copy from the given ladder", method)
		}
	}
	if placed.EditionID == nil {
		t.Fatal("EditionID = nil, want the matched release recorded as the edition")
	}
	edition, err := librarydb.New(opened.Read()).GetEditionByExternalID(t.Context(), librarydb.GetEditionByExternalIDParams{
		Provider: music.ProviderRelease, ExternalID: "release-of-greatest-hits",
	})
	if err != nil {
		t.Fatalf("GetEditionByExternalID: %v, want the matched release", err)
	}
	if edition.ID != *placed.EditionID {
		t.Errorf("edition = %d, want the placed unit's own %d", edition.ID, *placed.EditionID)
	}
	for _, want := range []string{
		"Raferasom/Greatest Hits (2023)/Raferasom - 1-01 - Hivu Zeb.flac",
		"Raferasom/Greatest Hits (2023)/Raferasom - 3-06 - Ces the Sele.flac",
	} {
		if _, err := fsys.Stat(path.Join(commitDestRoot, want)); err != nil {
			t.Errorf("%q was not placed: %v", want, err)
		}
	}
}

// A new album takes MusicBrainz's spelling at import, as enrichment would: tags saying "Come The Reeds" showed up
// as a rename to "Come the Reeds" right after the import (found live 2026-10-21).
func TestCommitMatchedUnit_NamesANewAlbumAsMusicBrainzSpellsIt(t *testing.T) {
	committer, _, fsys := newCommitter(t, true)
	content := []byte("passion bytes")
	writeCommitSourceFile(t, fsys, "Tamuvo/02-passion.flac", content)
	unit := testUnit("Tamuvo", []inspect.File{{RelPath: "Tamuvo/02-passion.flac", SizeBytes: int64(len(content))}})
	tags := music.UnitTagSourceFor(commitSourceRoot, []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Tamuvo/02-passion.flac"), Tags: mediatool.Tags{
			"album": "Here Come The Kites", "artist": "TAMUVO", "date": "2021", "tracknumber": "2", "title": "Passion (Album Version)"},
	}})
	best := model.Identification{
		Strategy: "parse", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}
	released := int64(2018)
	matched := &music.AlbumPlacement{
		ReleaseMBID: "release-of-kites", AlbumTitle: "Here Come the Kites", ArtistName: "Tamuvo", ReleaseYear: &released, DiscCount: 1,
		Tracks: map[string]music.ReleaseTrack{"Tamuvo/02-passion.flac": {Disc: 1, Position: 2, Title: "Passion"}},
	}
	if _, err := committer.CommitMatchedUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID, matched, nil, "", ""); err != nil {
		t.Fatalf("CommitMatchedUnit: %v", err)
	}
	want := "Tamuvo/Here Come the Kites (2018)/Tamuvo - 02 - Passion.flac"
	if _, err := fsys.Stat(path.Join(commitDestRoot, want)); err != nil {
		t.Errorf("%q was not placed: %v", want, err)
	}
}

// Rename-on-import off is Lidarr's own "rename tracks" switch: the template
// still decides the folders, the file keeps the name it arrived with.
func TestCommitUnit_KeepsTheSourceFileNameWhenRenamingIsOff(t *testing.T) {
	committer, opened, fsys := newCommitterRenaming(t, true, func() bool { return false })

	track := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/eac-01_airbag.flac", track)

	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/eac-01_airbag.flac", SizeBytes: int64(len(track))},
	})
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/eac-01_airbag.flac"),
		Tags: mediatool.Tags{
			"album": "KI Pecezinu", "albumartist": "Katupoken", "date": "1997-06-16",
			"tracknumber": "1", "title": "Sesoge",
		},
	}}
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit,
		best, music.UnitTagSourceFor(commitSourceRoot, probes), commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	paths, err := library.NewPhysical(opened).PathsForObject(t.Context(), placed.MediaObjectIDs[0])
	if err != nil {
		t.Fatalf("PathsForObject: %v", err)
	}
	want := "Katupoken/KI Pecezinu (1997)/eac-01_airbag.flac"
	if paths[0].RelPath != want {
		t.Errorf("RelPath = %q, want %q", paths[0].RelPath, want)
	}
}

// Lidarr's "Import Extra Files": a sidecar named like a track follows the track's new name, an
// album-wide one keeps its name in the album folder, and nothing already there is overwritten.
func TestCommitUnit_BringsListedExtraFilesAlong(t *testing.T) {
	committer, _, fsys := newCommitterWith(t, true, func(config *music.CommitterConfig) {
		config.ExtraFiles = func(int64) []string { return []string{"lrc", "cue"} }
	})

	track := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "KI Pecezinu/01 Sesoge.flac", track)
	writeCommitSourceFile(t, fsys, "KI Pecezinu/01 Sesoge.LRC", []byte("[00:01]lyrics"))
	writeCommitSourceFile(t, fsys, "KI Pecezinu/KI Pecezinu.cue", []byte("FILE"))
	writeCommitSourceFile(t, fsys, "KI Pecezinu/rip.log", []byte("log"))
	writeCommitSourceFile(t, fsys, "KI Pecezinu/folder.jpg", []byte("jpg"))
	existing := path.Join(commitDestRoot, "Katupoken/KI Pecezinu (1997)/KI Pecezinu.cue")
	writeCommitSourceFile(t, fsys, "../../"+strings.TrimPrefix(existing, "/"), []byte("already here"))

	unit := testUnit("KI Pecezinu", []inspect.File{{RelPath: "KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track))}})
	for _, relPath := range []string{"KI Pecezinu/01 Sesoge.LRC", "KI Pecezinu/KI Pecezinu.cue", "KI Pecezinu/rip.log", "KI Pecezinu/folder.jpg"} {
		unit.Other = append(unit.Other, inspect.File{RelPath: relPath, SizeBytes: 3})
	}
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "KI Pecezinu/01 Sesoge.flac"),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": "Katupoken", "date": "1997", "tracknumber": "1", "title": "Sesoge"},
	}}
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best,
		music.UnitTagSourceFor(commitSourceRoot, probes), commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	wantPlaced := []string{"Katupoken/KI Pecezinu (1997)/Katupoken - 01 - Sesoge.lrc"}
	if !reflect.DeepEqual(placed.Extras, wantPlaced) || placed.RootFolderID != commitDestRootID {
		t.Errorf("Extras = %v on root %d, want %v on %d", placed.Extras, placed.RootFolderID, wantPlaced, commitDestRootID)
	}
	if len(placed.ExtrasSkipped) != 1 || !strings.Contains(placed.ExtrasSkipped[0], "already exists") {
		t.Errorf("ExtrasSkipped = %v, want the existing cue sheet", placed.ExtrasSkipped)
	}
	if got := readAt(t, fsys, path.Join(commitDestRoot, wantPlaced[0])); got != "[00:01]lyrics" {
		t.Errorf("lyrics = %q", got)
	}
	if got := readAt(t, fsys, existing); got != "already here" {
		t.Errorf("existing cue sheet = %q, want it untouched", got)
	}
}

// Sonarr's Change File Date and Set Permissions reach the placed track and its folders.
func TestCommitUnit_AppliesTheLibrarysFileDateAndPermissions(t *testing.T) {
	fileManagement := settings.DefaultFileManagement
	fileManagement.ChangeFileDate = settings.FileDateReleaseDate
	fileManagement.SetPermissions = true
	fileManagement.ChmodFolder = "775"
	fileManagement.ChownGroup = "media"
	committer, opened, fsys := newCommitterWith(t, true, func(config *music.CommitterConfig) {
		config.Categories = fakeCategories{commitCategoryID: {
			ID: commitCategoryID, MonitorDiscovered: settings.MonitorDiscoveredMonitored, FileManagement: fileManagement,
		}}
		config.GroupID = func(name string) (int, error) {
			if name != "media" {
				return 0, errors.New("no such group")
			}
			return 1001, nil
		}
	})
	track := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "KI Pecezinu/01 Sesoge.flac", track)
	unit := testUnit("KI Pecezinu", []inspect.File{{RelPath: "KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track))}})
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "KI Pecezinu/01 Sesoge.flac"),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": "Katupoken", "date": "1997-06-16", "tracknumber": "1", "title": "Sesoge"},
	}}
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best,
		music.UnitTagSourceFor(commitSourceRoot, probes), commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	if len(placed.PathWarnings) != 0 {
		t.Errorf("PathWarnings = %v, want none", placed.PathWarnings)
	}
	paths, err := library.NewPhysical(opened).PathsForObject(t.Context(), placed.MediaObjectIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	fileAbs := path.Join(commitDestRoot, paths[0].RelPath)
	info, err := fsys.Stat(fileAbs)
	if err != nil {
		t.Fatal(err)
	}
	released := time.Date(1997, time.June, 16, 0, 0, 0, 0, time.UTC)
	if !info.ModTime.Equal(released) || info.Mode.Perm() != 0o664 || info.GID != 1001 {
		t.Errorf("track: modified %v mode %04o group %d, want %v 0664 1001", info.ModTime, info.Mode.Perm(), info.GID, released)
	}
	folder, err := fsys.Stat(path.Dir(fileAbs))
	if err != nil || folder.Mode.Perm() != 0o775 || folder.GID != 1001 {
		t.Errorf("album folder = %+v, %v; want mode 0775 group 1001", folder, err)
	}
	root, err := fsys.Stat(commitDestRoot)
	if err != nil || root.GID == 1001 {
		t.Errorf("root = %+v, %v; want the host's root left alone", root, err)
	}
}

// A group that does not resolve is reported, and the album still imports.
func TestCommitUnit_ReportsAPermissionFailureWithoutFailingTheImport(t *testing.T) {
	fileManagement := settings.DefaultFileManagement
	fileManagement.SetPermissions = true
	fileManagement.ChownGroup = "nosuchgroup"
	committer, _, fsys := newCommitterWith(t, true, func(config *music.CommitterConfig) {
		config.Categories = fakeCategories{commitCategoryID: {
			ID: commitCategoryID, MonitorDiscovered: settings.MonitorDiscoveredMonitored, FileManagement: fileManagement,
		}}
	})
	track := []byte("airbag bytes")
	writeCommitSourceFile(t, fsys, "KI Pecezinu/01 Sesoge.flac", track)
	unit := testUnit("KI Pecezinu", []inspect.File{{RelPath: "KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(track))}})
	probes := []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "KI Pecezinu/01 Sesoge.flac"),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": "Katupoken", "tracknumber": "1", "title": "Sesoge"},
	}}
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}
	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best,
		music.UnitTagSourceFor(commitSourceRoot, probes), commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	warnings := placed.PathWarnings[placed.MediaObjectIDs[0]]
	if len(warnings) != 1 || !strings.Contains(warnings[0], `group "nosuchgroup"`) {
		t.Errorf("warnings = %v, want the group named", warnings)
	}
}

// A unit with no artist or album tag is named by its release-named folder, path included: the files
// began "- 01" with no artist folder when only the tags were read (found 2026-09-30).
func TestCommitUnit_NamesAnUntaggedUnitByItsFolder(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	writeCommitSourceFile(t, fsys, "Qozuvek Tarimo-Ilvaran Sepho-2020-WEB/01 - Varosu Neki.flac", []byte("one"))
	unit := testUnit("Qozuvek Tarimo-Ilvaran Sepho-2020-WEB", []inspect.File{
		{RelPath: "Qozuvek Tarimo-Ilvaran Sepho-2020-WEB/01 - Varosu Neki.flac", SizeBytes: 3},
	})
	tags := music.UnitTagSourceFor(commitSourceRoot, []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, "Qozuvek Tarimo-Ilvaran Sepho-2020-WEB/01 - Varosu Neki.flac"),
		Tags: mediatool.Tags{"tracknumber": "1", "title": "Varosu Neki"},
	}})

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, model.Identification{
		Strategy: "parse", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}, tags, commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	var relPath string
	if err := opened.Read().QueryRowContext(t.Context(),
		"SELECT rel_path FROM library_path WHERE media_object_id = ?", placed.MediaObjectIDs[0]).Scan(&relPath); err != nil {
		t.Fatalf("read path: %v", err)
	}
	if !strings.HasPrefix(relPath, "Qozuvek Tarimo/Ilvaran Sepho") || !strings.Contains(relPath, "/Qozuvek Tarimo - 01 - Varosu Neki.flac") {
		t.Errorf("placed at %q, want under Qozuvek Tarimo/Ilvaran Sepho and named with the artist", relPath)
	}
}

// A unit whose second file cannot be placed takes back the first, rather than leaving a file nothing
// tracks in the library (found 2026-09-30: a stray track 1 after a failed import).
func TestCommitUnit_AFailedUnitTakesBackWhatItPlaced(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	fsys.SetHardlinkSupported(false)
	fsys.SetReflinkSupported(false)
	fsys.SetRenameSupported(false)
	first, second := []byte("first track bytes"), []byte("second track bytes")
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/01 Sesoge.flac", first)
	writeCommitSourceFile(t, fsys, "Katupoken/KI Pecezinu/02 Bafu.flac", second)
	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{
		{RelPath: "Katupoken/KI Pecezinu/01 Sesoge.flac", SizeBytes: int64(len(first))},
		// A wrong size fails the copy's verification: the second file cannot be placed.
		{RelPath: "Katupoken/KI Pecezinu/02 Bafu.flac", SizeBytes: int64(len(second)) + 1},
	})
	probes := []mediatool.Probe{
		{Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac"), Tags: mediatool.Tags{"album": "KI Pecezinu", "tracknumber": "1"}},
		{Path: path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/02 Bafu.flac"), Tags: mediatool.Tags{"album": "KI Pecezinu", "tracknumber": "2"}},
	}
	best := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}

	if _, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, music.UnitTagSourceFor(commitSourceRoot, probes), commitCategoryID); err == nil {
		t.Fatal("CommitUnit = nil, want the second file's failure")
	}
	if left := filesUnder(t, fsys, commitDestRoot); len(left) != 0 {
		t.Errorf("files left in the library = %v, want none", left)
	}
	var works int
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work").Scan(&works); err != nil || works != 0 {
		t.Errorf("works = %d (%v), want the album ENSURE added given back", works, err)
	}
	if _, err := fsys.Stat(path.Join(commitSourceRoot, "Katupoken/KI Pecezinu/01 Sesoge.flac")); err != nil {
		t.Errorf("the source of the taken-back file: %v", err)
	}
}

func filesUnder(t *testing.T, fsys *fsx.Mem, directory string) []string {
	t.Helper()
	entries, err := fsys.ReadDir(directory)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", directory, err)
	}
	var files []string
	for _, entry := range entries {
		name := path.Join(directory, entry.Name)
		if entry.IsDir {
			files = append(files, filesUnder(t, fsys, name)...)
		} else {
			files = append(files, name)
		}
	}
	return files
}

// A store error after the files were registered must not leave files nothing tracks, or rows for files taken back.
func TestCommitUnit_ALateIdentityFailureTakesBackFilesAndRows(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	track := []byte("airbag bytes")
	source := "Katupoken/KI Pecezinu/01 Sesoge.flac"
	writeCommitSourceFile(t, fsys, source, track)
	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{{RelPath: source, SizeBytes: int64(len(track))}})
	tags := music.UnitTagSourceFor(commitSourceRoot, []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, source),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": "Katupoken", "date": "1997-06-16", "tracknumber": "1", "title": "Sesoge"},
	}})
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(),
		`CREATE TRIGGER refuse_links BEFORE INSERT ON work_file BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	if _, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID); err == nil {
		t.Fatal("CommitUnit succeeded although the identity step failed")
	}

	for _, table := range []string{"library_path", "media_object", "work"} {
		var rows int
		if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&rows); err != nil || rows != 0 {
			t.Errorf("%s rows = %d (%v), want 0 after the take-back", table, rows, err)
		}
	}
	var files func(directory string) []string
	files = func(directory string) []string {
		var found []string
		entries, _ := fsys.ReadDir(directory)
		for _, entry := range entries {
			if entry.IsDir {
				found = append(found, files(path.Join(directory, entry.Name))...)
			} else {
				found = append(found, path.Join(directory, entry.Name))
			}
		}
		return found
	}
	if left := files(commitDestRoot); len(left) != 0 {
		t.Errorf("destination root holds files %v, want none", left)
	}
}

// A wanted-parts failure after the files are placed and linked is the next scan's to repair, never a reason to report the album unplaced.
func TestCommitUnit_AFailedWantedDiscoveryKeepsTheCommittedAlbum(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	track := []byte("airbag bytes")
	source := "Katupoken/KI Pecezinu/01 Sesoge.flac"
	writeCommitSourceFile(t, fsys, source, track)
	unit := testUnit("Katupoken/KI Pecezinu", []inspect.File{{RelPath: source, SizeBytes: int64(len(track))}})
	tags := music.UnitTagSourceFor(commitSourceRoot, []mediatool.Probe{{
		Path: path.Join(commitSourceRoot, source),
		Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": "Katupoken", "date": "1997-06-16", "tracknumber": "1", "title": "Sesoge"},
	}})
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(),
		`CREATE TRIGGER refuse_wanted BEFORE INSERT ON desired_item BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit = %v, want the committed album kept although its wanted parts could not be discovered", err)
	}
	if placed.WorkID == 0 || len(placed.MediaObjectIDs) != 1 {
		t.Errorf("placed = %+v, want the work and its one file", placed)
	}
}

// More files of an album the library holds go to the root its files are on, whatever the artist tag and free space say.
func TestCommitUnit_AKnownAlbumKeepsToTheRootItsFilesAreOn(t *testing.T) {
	committer, opened, fsys, roots := newCommitterTwoRoots(t)
	physical := library.NewPhysical(opened)
	best := model.Identification{
		Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}
	commit := func(folder, artist string) int64 {
		t.Helper()
		relPath := folder + "/01 Sesoge.flac"
		writeCommitSourceFile(t, fsys, relPath, []byte("bytes of "+folder))
		unit := testUnit(folder, []inspect.File{{RelPath: relPath, SizeBytes: int64(len("bytes of " + folder))}})
		tags := music.UnitTagSourceFor(commitSourceRoot, []mediatool.Probe{{
			Path: path.Join(commitSourceRoot, relPath),
			Tags: mediatool.Tags{"album": "KI Pecezinu", "albumartist": artist, "tracknumber": "1", "title": "Sesoge"},
		}})
		placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, unit, best, tags, commitCategoryID)
		if err != nil {
			t.Fatalf("CommitUnit %s: %v", folder, err)
		}
		paths, err := physical.PathsForObject(t.Context(), placed.MediaObjectIDs[0])
		if err != nil || len(paths) != 1 {
			t.Fatalf("PathsForObject: %+v %v", paths, err)
		}
		return paths[0].RootFolderID
	}
	if first := commit("First", "Katupoken"); first != commitDestRootEmptierID {
		t.Fatalf("first copy on root %d, want the emptier %d", first, commitDestRootEmptierID)
	}
	rootA, rootB := roots.roots[commitDestRootID], roots.roots[commitDestRootEmptierID]
	rootA.FreeBytes, rootB.FreeBytes = rootB.FreeBytes, rootA.FreeBytes
	rootA.TotalBytes, rootB.TotalBytes = rootB.TotalBytes, rootA.TotalBytes
	roots.roots[commitDestRootID], roots.roots[commitDestRootEmptierID] = rootA, rootB

	if second := commit("Second", "Katupoken Ensemble"); second != commitDestRootEmptierID {
		t.Errorf("second copy on root %d, want %d where the album's files are", second, commitDestRootEmptierID)
	}
}

// Two discs with no disc tag, the disc only in the file names and the album tag's "(Disc N)": one album, the multi-disc
// format, and no disc marker in the folder (found in a real import: both discs' track 01 shared a folder).
func TestCommitUnit_ReadsDiscsFromNamesAndAlbumSuffixOfAnUntaggedBoxSet(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	const folder = "Example Band/Live Set"
	names := []string{"Example Band - 1-01 - Opener.flac", "Example Band - 2-01 - Encore.flac"}
	albums := []string{"Live Set (Disc 1)", "Live Set (Disc 2)"}
	var files []inspect.File
	var probes []mediatool.Probe
	for index, name := range names {
		writeCommitSourceFile(t, fsys, folder+"/"+name, []byte(name))
		files = append(files, inspect.File{RelPath: folder + "/" + name, SizeBytes: int64(len(name))})
		probes = append(probes, mediatool.Probe{
			Path: path.Join(commitSourceRoot, folder, name),
			Tags: mediatool.Tags{"album": albums[index], "albumartist": "Example Band", "date": "2001", "tracknumber": "1", "title": []string{"Opener", "Encore"}[index]},
		})
	}
	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, testUnit(folder, files), model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}, music.UnitTagSourceFor(commitSourceRoot, probes), commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	var discs, paths []string
	for _, id := range placed.MediaObjectIDs {
		var relPath string
		if err := opened.Read().QueryRowContext(t.Context(), "SELECT rel_path FROM library_path WHERE media_object_id = ?", id).Scan(&relPath); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, relPath)
	}
	for _, relPath := range paths {
		if strings.Contains(relPath, "(Disc") {
			t.Errorf("%q keeps the disc marker in the folder", relPath)
		}
		discs = append(discs, relPath)
	}
	if len(discs) != 2 || discs[0] == discs[1] || !strings.Contains(discs[0]+discs[1], "1-01") || !strings.Contains(discs[0]+discs[1], "2-01") {
		t.Errorf("paths = %v, want the two discs' track 01 named apart in the multi-disc format", paths)
	}
}

// A second file with the same tags is a copy: both are placed, neither over the other.
func TestCommitUnit_PlacesACopyBesideItsOriginal(t *testing.T) {
	committer, opened, fsys := newCommitter(t, true)
	var files []inspect.File
	var probes []mediatool.Probe
	for index, name := range []string{"Ada Quill - Tides/01 Song.flac", "Ada Quill - Tides/01 Song(1).flac"} {
		writeCommitSourceFile(t, fsys, name, []byte([]string{"one", "two"}[index]))
		files = append(files, inspect.File{RelPath: name, SizeBytes: 3})
		probes = append(probes, mediatool.Probe{Path: path.Join(commitSourceRoot, name), Tags: mediatool.Tags{
			"album": "Tides", "albumartist": "Ada Quill", "tracknumber": "1", "title": "Song",
		}})
	}
	placed, err := committer.CommitUnit(t.Context(), commitSourceRoot, testUnit("Ada Quill - Tides", files), model.Identification{
		Strategy: "parse", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: "musicbrainz:release-group", ExternalID: releaseGroupMBID, Confidence: 0.95},
	}, music.UnitTagSourceFor(commitSourceRoot, probes), commitCategoryID)
	if err != nil {
		t.Fatalf("CommitUnit: %v", err)
	}
	seen := map[string]bool{}
	for _, object := range placed.MediaObjectIDs {
		var relPath string
		if err := opened.Read().QueryRowContext(t.Context(), "SELECT rel_path FROM library_path WHERE media_object_id = ?", object).Scan(&relPath); err != nil {
			t.Fatalf("read path: %v", err)
		}
		seen[relPath] = true
	}
	if len(placed.MediaObjectIDs) != 2 || len(seen) != 2 {
		t.Errorf("placed %v, want two files under two names", seen)
	}
}
