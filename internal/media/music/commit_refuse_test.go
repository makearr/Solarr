package music_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// bitrateFirstRules judges two mp3s of one track by how near each is to 320 kbps.
const bitrateFirstRules = `{"quality_profile":"mp3-320","compare":["audio_codec","bitrate_distance","score"],` +
	`"tiers":{"audio_codec":[["flac"],["mp3"]]},` +
	`"targets":{"bitrate":[{"when":{"audio_codec":"mp3"},"min":"32kbps","ideal":"320kbps","max":"400kbps"}]}}`

const upgradeReleaseGroup = "rg-upgrade-album"

// upgradeEnv is an album of two tracks the library already holds as measured mp3s, and a committer that judges.
type upgradeEnv struct {
	ladder     []mover.PlaceMethod
	categories fakeCategories
	search     *searchTestEnv
	fsys       *fsx.Mem
	committer  music.Committer
	item       librarydb.DesiredItem
	// owned are the held files by track number, as placed paths below the root.
	owned map[int]string
	// releaseTitle is what the next committed download was named.
	releaseTitle string
}

func newUpgradeEnv(t *testing.T, ownedKbps int64) *upgradeEnv {
	t.Helper()
	env := newSearchTestEnv(t)
	workID := env.createWork(t, "Pale Harbour", 2011)
	if err := env.library.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if _, err := queries.CreateWorkPart(ctx, librarydb.CreateWorkPartParams{WorkID: workID, MediaRef: "disc1:track2", SortKey: "0002", Monitored: 1}); err != nil {
			return err
		}
		return queries.LinkWorkExternalID(ctx, librarydb.LinkWorkExternalIDParams{
			Provider: music.ProviderReleaseGroup, ExternalID: upgradeReleaseGroup, WorkID: workID, Confidence: 1, FirstSeenAt: 1,
		})
	}); err != nil {
		t.Fatalf("parts and external id: %v", err)
	}
	env.creditArtist(t, workID, "Mirela Tovan")
	item := env.wantWork(t, workID, "Pale Harbour", bitrateFirstRules)

	fsys := fsx.NewMem(env.clock)
	for _, directory := range []string{commitSourceRoot, commitDestRoot} {
		if err := fsys.MkdirAll(directory, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}
	plentyFree := int64(1 << 30)
	desired := library.NewDesired(env.library)
	upgrade := &upgradeEnv{search: env, fsys: fsys, item: item, owned: map[int]string{}}
	upgrade.categories = fakeCategories{item.CategoryID: {ID: item.CategoryID, MonitorDiscovered: settings.MonitorDiscoveredMonitored}}
	committer := music.NewCommitter(music.CommitterConfig{
		Preferred:      library.NewNamesStore(env.library),
		TransferLadder: func() []mover.PlaceMethod { return upgrade.ladder },
		FS:             fsys,
		Roots: &fakePlacementRoots{
			roots: map[int64]settings.RootFolder{commitDestRootID: {
				ID: commitDestRootID, Path: commitDestRoot, Online: true, Writable: true, FreeBytes: &plentyFree, TotalBytes: &plentyFree,
			}},
			categoryRoots: []settings.CategoryRoot{{CategoryID: item.CategoryID, RootFolderID: commitDestRootID, AcceptsNew: true}},
		},
		Affinity: newFakePlacementAffinity(), Physical: library.NewPhysical(env.library), Identity: library.NewIdentity(env.library),
		Desired:    &desired,
		Categories: upgrade.categories,
		Clock:      env.clock, DefaultProfileID: item.ProfileID, Snapshot: env.settings.Snapshot,
		ExtraFiles: func(int64) []string { return []string{"lrc"} },
		Logger:     slog.New(slog.DiscardHandler),
	})
	upgrade.committer = committer

	// The held album arrived by an earlier import, then the probe measured it.
	placed, err := upgrade.commit(t, "held", []arrival{{track: 1, codec: "mp3", kbps: ownedKbps}, {track: 2, codec: "mp3", kbps: ownedKbps}})
	if err != nil {
		t.Fatalf("commit the held album: %v", err)
	}
	physical := library.NewPhysical(env.library)
	for _, object := range placed.MediaObjectIDs {
		if err := physical.RecordMeasured(t.Context(), object, library.AttributeClaim{AudioCodec: "mp3", Container: "mp3"},
			library.MeasuredScalars{AudioBitrate: ownedKbps * 1000, OverallBitrate: ownedKbps * 1000}, "", 1); err != nil {
			t.Fatalf("RecordMeasured: %v", err)
		}
	}
	measured, err := desired.MeasuredFiles(t.Context(), workID)
	if err != nil || len(measured) != 2 {
		t.Fatalf("held files on tracks = %v, %v; want both tracks held", measured, err)
	}
	for _, file := range measured {
		track, _ := strconv.Atoi(strings.TrimPrefix(file.MediaRef, "disc1:track"))
		upgrade.owned[track] = upgrade.relPathOf(t, file.MediaObjectID)
	}
	return upgrade
}

// arrival is one file of a download: the track it is and what the probe measured of it.
type arrival struct {
	track int
	codec string
	kbps  int64
	// lyrics brings a lyrics file named like the track.
	lyrics bool
}

func (u *upgradeEnv) source(folder string, file arrival) string {
	return path.Join(folder, "0"+strconv.Itoa(file.track)+" Track "+strconv.Itoa(file.track)+"."+file.codec)
}

// commit places a download folder of the arrivals as the album.
func (u *upgradeEnv) commit(t *testing.T, folder string, files []arrival) (music.Placed, error) {
	t.Helper()
	unit := inspect.Unit{Directory: folder}
	var probes []mediatool.Probe
	for _, file := range files {
		rel := u.source(folder, file)
		content := []byte(folder + " " + rel)
		writeCommitSourceFile(t, u.fsys, rel, content)
		unit.Media = append(unit.Media, inspect.File{RelPath: rel, SizeBytes: int64(len(content))})
		if file.lyrics {
			lyrics := strings.TrimSuffix(rel, path.Ext(rel)) + ".lrc"
			writeCommitSourceFile(t, u.fsys, lyrics, []byte("[00:01]la"))
			unit.Other = append(unit.Other, inspect.File{RelPath: lyrics, SizeBytes: 9})
		}
		probes = append(probes, mediatool.Probe{
			Path:     path.Join(commitSourceRoot, rel),
			Tags:     mediatool.Tags{"album": "Pale Harbour", "albumartist": "Mirela Tovan", "tracknumber": strconv.Itoa(file.track), "title": "Track " + strconv.Itoa(file.track)},
			Measured: mediatool.Measured{AudioCodec: file.codec, AudioBitrate: file.kbps * 1000, OverallBitrate: file.kbps * 1000},
		})
	}
	best := model.Identification{
		Strategy: "embedded-tag", Confidence: 0.95,
		ExternalID: &model.ExternalID{Provider: music.ProviderReleaseGroup, ExternalID: upgradeReleaseGroup, Confidence: 0.95},
	}
	matched := &music.AlbumPlacement{DiscCount: 1, Tracks: map[string]music.ReleaseTrack{}}
	for _, file := range files {
		matched.Tracks[u.source(folder, file)] = music.ReleaseTrack{Disc: 1, Position: file.track, Title: "Track " + strconv.Itoa(file.track)}
	}
	return u.committer.CommitMatchedUnit(t.Context(), commitSourceRoot, unit, best, music.UnitTagSourceFor(commitSourceRoot, probes), u.item.CategoryID, matched, nil, u.releaseTitle, "")
}

func (u *upgradeEnv) relPathOf(t *testing.T, mediaObjectID int64) string {
	t.Helper()
	paths, err := library.NewPhysical(u.search.library).PathsForObject(t.Context(), mediaObjectID)
	if err != nil || len(paths) != 1 {
		t.Fatalf("paths of %d = %v, %v", mediaObjectID, paths, err)
	}
	return paths[0].RelPath
}

// libraryFiles is every file below the library root.
func (u *upgradeEnv) libraryFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	var walk func(directory string)
	walk = func(directory string) {
		entries, err := u.fsys.ReadDir(directory)
		if err != nil {
			t.Fatalf("ReadDir(%q): %v", directory, err)
		}
		for _, entry := range entries {
			name := path.Join(directory, entry.Name)
			if entry.IsDir {
				walk(name)
			} else {
				files = append(files, strings.TrimPrefix(name, commitDestRoot+"/"))
			}
		}
	}
	walk(commitDestRoot)
	slices.Sort(files)
	return files
}

// refusals counts the REJECT_WORSE decisions recorded for the album.
func (u *upgradeEnv) refusals(t *testing.T) int {
	t.Helper()
	var count int
	if err := u.search.library.Read().QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM import_decision WHERE desired_item_id = ? AND outcome = ?", u.item.ID, library.ImportDecisionRejectWorse).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (u *upgradeEnv) ownedFiles() []string {
	return []string{u.owned[1], u.owned[2]}
}

func upgradeName(rel string) string {
	return strings.TrimSuffix(rel, path.Ext(rel)) + " [upgrade]" + path.Ext(rel)
}

func notAnUpgrade() model.Rejection {
	return model.Rejection{Rule: judge.RuleNotAnUpgrade, Field: "quality", Wanted: "strictly better than the owned file", Got: "no better"}
}

// A download whose every track strictly beats the held file is placed beside it under a free name, the held files
// untouched until the cutoff check settles them; the same extension would otherwise collide and fail the album.
func TestCommitMatchedUnit_TracksThatStrictlyWinArePlacedBesideTheHeldFiles(t *testing.T) {
	env := newUpgradeEnv(t, 128)
	placed, err := env.commit(t, "better", []arrival{{track: 1, codec: "mp3", kbps: 320}, {track: 2, codec: "mp3", kbps: 320}})
	if err != nil {
		t.Fatalf("CommitMatchedUnit: %v", err)
	}
	var placedFiles []string
	for _, object := range placed.MediaObjectIDs {
		placedFiles = append(placedFiles, env.relPathOf(t, object))
	}
	want := []string{upgradeName(env.owned[1]), upgradeName(env.owned[2])}
	if !reflect.DeepEqual(placedFiles, want) {
		t.Errorf("placed %v, want %v", placedFiles, want)
	}
	all := append(env.ownedFiles(), want...)
	slices.Sort(all)
	if got := env.libraryFiles(t); !reflect.DeepEqual(got, all) {
		t.Errorf("library holds %v, want the held files and the upgrades %v", got, all)
	}
	if got := env.refusals(t); got != 0 {
		t.Errorf("%d refusals recorded, want none", got)
	}

	// The cutoff check the import queues measures the upgrades and recycles the held files as replaced.
	env.recordImport(t, placed)
	physical := library.NewPhysical(env.search.library)
	for _, object := range placed.MediaObjectIDs {
		if err := physical.RecordMeasured(t.Context(), object, library.AttributeClaim{AudioCodec: "mp3", Container: "mp3"},
			library.MeasuredScalars{AudioBitrate: 320_000, OverallBitrate: 320_000}, "", 1); err != nil {
			t.Fatalf("RecordMeasured: %v", err)
		}
	}
	if err := library.NewDesired(env.search.library).SetAlbumState(t.Context(), env.item.ID, music.ItemStateUpgradable, 2); err != nil {
		t.Fatalf("SetAlbumState: %v", err)
	}
	recycled := runReplacement(t, env.search, env.item)
	held := map[int64]bool{}
	measured, err := library.NewDesired(env.search.library).MeasuredFiles(t.Context(), env.item.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range measured {
		held[file.MediaObjectID] = true
	}
	for _, object := range placed.MediaObjectIDs {
		if !held[object] {
			t.Errorf("upgrade %d is on no track after the cutoff check", object)
		}
	}
	if len(recycled) != 2 || slices.ContainsFunc(placed.MediaObjectIDs, func(object int64) bool { _, gone := recycled[object]; return gone }) {
		t.Errorf("recycled %v, want the two held files, as replaced", recycled)
	}
	for _, replaced := range recycled {
		if !replaced {
			t.Errorf("recycled %v, want every one recycled as replaced", recycled)
		}
	}
}

// recordImport records the placement as a manual import's, which the cutoff check reads as arrived files.
func (u *upgradeEnv) recordImport(t *testing.T, placed music.Placed) {
	t.Helper()
	sessions := library.NewImportSessions(u.search.library)
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: commitSourceRoot, Origin: "manual", StartedAt: 1})
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	units, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: ".", Shape: "album", FileCount: 2, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatalf("AddUnits: %v", err)
	}
	if err := sessions.RecordPlacement(t.Context(), units[0], library.Placement{WorkID: placed.WorkID, MediaObjectIDs: placed.MediaObjectIDs}); err != nil {
		t.Fatalf("RecordPlacement: %v", err)
	}
}

// A track that ties or loses keeps the held file: nothing is placed, the unit is refused with structured rejections and
// each refusal is recorded for the album.
func TestCommitMatchedUnit_ATieOrALossIsRefusedBeforeAnythingIsPlaced(t *testing.T) {
	for name, kbps := range map[string]int64{"tie": 128, "loss": 96} {
		t.Run(name, func(t *testing.T) {
			env := newUpgradeEnv(t, 128)
			_, err := env.commit(t, "worse", []arrival{{track: 1, codec: "mp3", kbps: kbps}, {track: 2, codec: "mp3", kbps: kbps}})
			var refused *batch.RejectedError
			if !errors.As(err, &refused) {
				t.Fatalf("err = %v, want a RejectedError", err)
			}
			want := batch.RejectedError{MediaType: "music", Rejections: []model.Rejection{notAnUpgrade(), notAnUpgrade()}}
			if !reflect.DeepEqual(*refused, want) {
				t.Errorf("refused %+v, want %+v", *refused, want)
			}
			if got := env.libraryFiles(t); !reflect.DeepEqual(got, env.ownedFiles()) {
				t.Errorf("library holds %v, want only the held files %v", got, env.ownedFiles())
			}
			if got := env.refusals(t); got != 2 {
				t.Errorf("%d refusals recorded, want 2", got)
			}
		})
	}
}

// A partly better album places only its winning tracks: the losing track and its lyrics stay in the download, its
// refusal is recorded, and the placement names exactly what was placed, so a revert takes back no more and no less.
func TestCommitMatchedUnit_AMixedAlbumPlacesOnlyTheTracksThatWin(t *testing.T) {
	env := newUpgradeEnv(t, 128)
	placed, err := env.commit(t, "mixed", []arrival{{track: 1, codec: "mp3", kbps: 320, lyrics: true}, {track: 2, codec: "mp3", kbps: 128, lyrics: true}})
	if err != nil {
		t.Fatalf("CommitMatchedUnit: %v", err)
	}
	if len(placed.MediaObjectIDs) != 1 {
		t.Fatalf("placed %d files, want the winning track only", len(placed.MediaObjectIDs))
	}
	winner := upgradeName(env.owned[1])
	if got := env.relPathOf(t, placed.MediaObjectIDs[0]); got != winner {
		t.Errorf("placed %q, want %q", got, winner)
	}
	lyrics := strings.TrimSuffix(winner, ".mp3") + ".lrc"
	if !reflect.DeepEqual(placed.Extras, []string{lyrics}) {
		t.Errorf("extras %v, want only the winner's lyrics %q", placed.Extras, lyrics)
	}
	want := append(env.ownedFiles(), winner, lyrics)
	slices.Sort(want)
	if got := env.libraryFiles(t); !reflect.DeepEqual(got, want) {
		t.Errorf("library holds %v, want %v", got, want)
	}
	if got := env.refusals(t); got != 1 {
		t.Errorf("%d refusals recorded, want the losing track's one", got)
	}
}

// A unit that fails after placing a winner takes it back: the held files are never touched before the new one is
// placed and recorded, so a failure part-way leaves the album as it was.
func TestCommitMatchedUnit_AFailurePartWayLeavesTheHeldAlbumAsItWas(t *testing.T) {
	env := newUpgradeEnv(t, 128)
	// Directories at every name the second upgrade could take make its placement fail after the first was placed.
	blocked := path.Join(commitDestRoot, upgradeName(env.owned[2]))
	for n := 1; n <= 50; n++ {
		if err := env.fsys.MkdirAll(blocked, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		blocked = path.Join(commitDestRoot, strings.Replace(upgradeName(env.owned[2]), "[upgrade]", "[upgrade "+strconv.Itoa(n+1)+"]", 1))
	}
	_, err := env.commit(t, "broken", []arrival{{track: 1, codec: "mp3", kbps: 320}, {track: 2, codec: "mp3", kbps: 320}})
	if err == nil {
		t.Fatal("commit succeeded, want the blocked second placement to fail it")
	}
	if got := env.libraryFiles(t); !reflect.DeepEqual(got, env.ownedFiles()) {
		t.Errorf("library holds %v, want only the held files %v", got, env.ownedFiles())
	}
	measured, err := library.NewDesired(env.search.library).MeasuredFiles(t.Context(), env.item.WorkID)
	if err != nil || len(measured) != 2 {
		t.Errorf("files on tracks = %v, %v; want the two held ones", measured, err)
	}
}

// A track held several times takes a file that beats any one held copy, wherever that copy is in the list: the cutoff
// check then keeps the best of them.
func TestCommitMatchedUnit_ATrackHeldSeveralTimesTakesAFileThatBeatsOneHeldCopy(t *testing.T) {
	env := newUpgradeEnv(t, 128)
	physical := library.NewPhysical(env.search.library)
	for _, held := range []struct {
		rel  string
		kbps int64
	}{{"Mirela Tovan/second copy.mp3", 64}, {"Mirela Tovan/third copy.mp3", 200}} {
		registered, err := physical.RegisterBatch(t.Context(), commitDestRootID, []library.PhysicalFile{
			{RelPath: held.rel, SizeBytes: 1, QuickHash: held.rel, FirstSeenAt: env.search.clock.Now()},
		})
		if err != nil {
			t.Fatalf("RegisterBatch: %v", err)
		}
		object := registered[0].MediaObjectID
		if err := env.search.library.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
			return librarydb.New(tx).AttachFile(ctx, librarydb.AttachFileParams{
				DesiredItemID: env.item.ID, MediaObjectID: object, Role: "primary", MediaRef: "disc1:track1", AddedAt: 1,
			})
		}); err != nil {
			t.Fatalf("AttachFile: %v", err)
		}
		if err := physical.RecordMeasured(t.Context(), object, library.AttributeClaim{AudioCodec: "mp3", Container: "mp3"},
			library.MeasuredScalars{AudioBitrate: held.kbps * 1000, OverallBitrate: held.kbps * 1000}, "", 1); err != nil {
			t.Fatalf("RecordMeasured: %v", err)
		}
	}
	placed, err := env.commit(t, "between", []arrival{{track: 1, codec: "mp3", kbps: 96}})
	if err != nil {
		t.Fatalf("CommitMatchedUnit: %v; want the file that beats the 64 kbps copy placed", err)
	}
	if len(placed.MediaObjectIDs) != 1 {
		t.Errorf("placed %d files, want 1", len(placed.MediaObjectIDs))
	}
}

// refusalOfHeld commits a worse copy of the held album through the real Committer, whatever unit it is asked for.
type refusalOfHeld struct {
	env *upgradeEnv
	t   *testing.T
}

func (r refusalOfHeld) CommitMatchedUnit(
	context.Context, string, inspect.Unit, model.Identification, music.Resolved, int64, *music.AlbumPlacement, []string, string, string) (music.Placed, error) {
	return r.env.commit(r.t, "worse", []arrival{{track: 1, codec: "mp3", kbps: 96}, {track: 2, codec: "mp3", kbps: 96}})
}

// A person's import that only partly beats what is held says which files were taken, so the others can stay held.
func TestCommitMatchedUnit_SaysWhichFilesItTook(t *testing.T) {
	env := newUpgradeEnv(t, 128)
	placed, err := env.commit(t, "mixed", []arrival{{track: 1, codec: "mp3", kbps: 320}, {track: 2, codec: "mp3", kbps: 96}})
	if err != nil {
		t.Fatalf("CommitMatchedUnit: %v", err)
	}
	if want := []string{env.source("mixed", arrival{track: 1, codec: "mp3"})}; !slices.Equal(placed.SourceRels, want) {
		t.Errorf("SourceRels = %v, want %v", placed.SourceRels, want)
	}
}
