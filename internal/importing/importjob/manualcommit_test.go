package importjob_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// fakeCommitter is importjob.Committer's own interface, faked -- ManualCommitter
// never needs a real placement.Resolve/library.Identity chain to verify its
// own re-derivation and error handling. workID must name a real work row
// (RecordPlacement's own import_unit.work_id carries a real FK), seeded by
// seedWork.
type fakeCommitter struct {
	lastPlacement *music.AlbumPlacement
	lastLadder    []string
	workID        int64
	// placed, keyed by the unit's directory, overrides workID for one call's own answer.
	// errFor, keyed the same way, makes one call fail instead.
	placed map[string]music.Placed
	errFor map[string]error

	calls []fakeCommitterCall
}

type fakeCommitterCall struct {
	sourceRoot string
	directory  string
	fileCount  int
	// mediaPaths is every file's own RelPath the caller actually reconstructed
	// -- externalID alone cannot catch a sibling-mismatch bug: it comes from
	// the unit's own already-decided CandidatesJSON, fixed independently of
	// which files reconstructUnit hands over, so a swapped-index bug leaves
	// externalID (and fileCount, when siblings happen to be the same size)
	// looking correct while committing the wrong sibling's actual files.
	mediaPaths []string
	otherPaths []string
	externalID string
	categoryID int64
	monitor    string
}

func (f *fakeCommitter) CommitMatchedUnit(
	_ context.Context, sourceRoot string, unit inspect.Unit, best model.Identification, _ music.Resolved,
	categoryID int64, matched *music.AlbumPlacement, ladder []string, _, monitor string,
) (music.Placed, error) {
	f.lastPlacement = matched
	f.lastLadder = ladder
	key := unit.Directory
	mediaPaths := make([]string, len(unit.Media))
	for i, m := range unit.Media {
		mediaPaths[i] = m.RelPath
	}
	var otherPaths []string
	for _, other := range unit.Other {
		otherPaths = append(otherPaths, other.RelPath)
	}
	f.calls = append(f.calls, fakeCommitterCall{
		otherPaths: otherPaths,
		sourceRoot: sourceRoot, directory: unit.Directory, fileCount: len(unit.Media), mediaPaths: mediaPaths,
		externalID: best.ExternalID.ExternalID, categoryID: categoryID, monitor: monitor,
	})
	if err, ok := f.errFor[key]; ok {
		return music.Placed{}, err
	}
	if placed, ok := f.placed[key]; ok {
		return placed, nil
	}
	return music.Placed{WorkID: f.workID}, nil
}

// manualCommitter places every held unit through music's importer, with committer as its placement.
func manualCommitter(fx *fixture, committer music.UnitCommitter) importjob.ManualCommitter {
	importer := music.NewImporter(music.ImporterConfig{Tool: fx.tool, Committer: committer})
	return importjob.NewManualCommitter(fx.fsys, fx.sessions(), library.NewPacks(fx.store), func(int64) batch.Importer { return importer })
}

// seedWork creates one real work row, for a fakeCommitter's own Placed.WorkID
// to name -- import_unit.work_id carries a real foreign key, so a test that
// exercises RecordPlacement needs a row that actually exists.
func seedWork(t *testing.T, fx *fixture) int64 {
	t.Helper()
	identity := library.NewIdentity(fx.store)
	resolutions, err := identity.ResolveWorksDetailed(t.Context(), fx.clock.Now(), []library.WorkLink{{
		Provider: "test", ExternalID: t.Name(),
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: t.Name(), SortTitle: t.Name()},
	}})
	if err != nil {
		t.Fatalf("seedWork: %v", err)
	}
	return resolutions[0].WorkID
}

// A unit DECIDE queued below threshold (a real release-group MBID at 0.95,
// against a 0.97 threshold) still carries that candidate -- CommitHeld places
// it using exactly that candidate, without re-running IDENTIFY.
func TestManualCommitter_CommitHeldPlacesAQueuedUnitUsingItsTopCandidate(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	catID := int64(7)
	job := fx.job(t, 0.99) // above a release-group tag (0.98): queues, not commits
	if err := fx.run(t, job, importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("List: %v, %+v", err, done)
	}
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 || units[0].Decision != library.UnitQueue {
		t.Fatalf("units = %+v, %v, want one QUEUE unit", units, err)
	}

	workID := seedWork(t, fx)
	committer := &fakeCommitter{workID: workID}
	manual := manualCommitter(fx, committer)
	placed, err := manual.CommitHeld(t.Context(), units[0].ID)
	if err != nil {
		t.Fatalf("CommitHeld: %v", err)
	}
	if placed.WorkID != workID {
		t.Errorf("WorkID = %d, want %d", placed.WorkID, workID)
	}
	if len(committer.calls) != 1 {
		t.Fatalf("committer was called %d times, want 1", len(committer.calls))
	}
	call := committer.calls[0]
	if call.fileCount != 2 || call.externalID != releaseGroupMBID || call.categoryID != catID {
		t.Errorf("call = %+v, want fileCount=2 externalID=%s categoryID=%d", call, releaseGroupMBID, catID)
	}

	updated, err := sessions.GetUnit(t.Context(), units[0].ID)
	if err != nil {
		t.Fatalf("GetUnit: %v", err)
	}
	if updated.Decision != library.UnitCommit {
		t.Errorf("Decision = %q, want COMMIT after the override", updated.Decision)
	}
	if updated.WorkID == nil || *updated.WorkID != workID {
		t.Errorf("WorkID = %v, want %d", updated.WorkID, workID)
	}
}

func TestManualCommitter_CommitHeldRefusesAUnitThatIsNotQueued(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	catID := int64(7)
	job := fx.job(t, 0.90) // clears the default threshold: COMMIT, not QUEUE
	if err := fx.run(t, job, importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if units[0].Decision != library.UnitCommit {
		t.Fatalf("unit decision = %q, want COMMIT (test setup)", units[0].Decision)
	}

	manual := manualCommitter(fx, &fakeCommitter{})
	_, err := manual.CommitHeld(t.Context(), units[0].ID)
	if !errors.Is(err, importjob.ErrUnitNotQueued) {
		t.Errorf("err = %v, want ErrUnitNotQueued", err)
	}
}

func TestManualCommitter_CommitHeldRefusesAUnitWithNoCandidate(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac") // no tags at all: IDENTIFY finds nothing
	catID := int64(7)
	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if units[0].Decision != library.UnitQueue || units[0].CandidatesJSON != "" {
		t.Fatalf("unit = %+v, want QUEUE with no candidates (test setup)", units[0])
	}

	manual := manualCommitter(fx, &fakeCommitter{})
	_, err := manual.CommitHeld(t.Context(), units[0].ID)
	if !errors.Is(err, importjob.ErrNoCandidate) {
		t.Errorf("err = %v, want ErrNoCandidate", err)
	}
}

func TestManualCommitter_CommitHeldRefusesWithNoSessionCategory(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.99) // queues; no CategoryID on the payload
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)

	manual := manualCommitter(fx, &fakeCommitter{})
	_, err := manual.CommitHeld(t.Context(), units[0].ID)
	if !errors.Is(err, importjob.ErrSessionHasNoCategory) {
		t.Errorf("err = %v, want ErrSessionHasNoCategory", err)
	}
}

// A source file removed between WALK and the manual override means a
// re-walk no longer matches the file count WALK originally recorded -- the
// override must refuse rather than place a different set of files than what
// IDENTIFY actually ranked.
func TestManualCommitter_CommitHeldRefusesWhenTheUnitChangedSinceInspection(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	catID := int64(7)
	job := fx.job(t, 0.99)
	if err := fx.run(t, job, importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)

	if err := fx.fsys.Remove(filepath.Join(root, "Artist/Album/02.flac")); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	manual := manualCommitter(fx, &fakeCommitter{})
	_, err := manual.CommitHeld(t.Context(), units[0].ID)
	if !errors.Is(err, importjob.ErrUnitChanged) {
		t.Errorf("err = %v, want ErrUnitChanged", err)
	}
}

// Two flat "albums" dropped in the same directory with restarting track
// numbers split into two sibling units sharing one rel_path (the same
// structural-fallback shape TestJob_MapsEachUnitInAClusterToItsOwnDecision
// exercises for the inline WALK-time path) -- found live-verifying todo 4.9
// against a real scene fixture. CommitHeld must place each sibling's own
// files, not the other one's: reconstructUnit re-derives through
// inspect.SplitDirectory (Walker's own per-cluster split order) and matches
// each unit back to its own group by position in ascending id order, the
// same order WALK originally emitted and persisted them in.
func TestManualCommitter_CommitHeldPlacesTheCorrectSiblingWhenUnitsShareADirectory(t *testing.T) {
	const otherReleaseGroupMBID = "12da0d0b-fcd0-499d-847f-d977177a2f87"
	fx := newFixture(t)
	write := func(relPath string) {
		writeFile(t, fx.fsys, filepath.Join(root, relPath), 200*1024)
		fx.clock.Advance(time.Minute)
	}
	write("Messy/01 First.flac")
	write("Messy/02 Second.flac")
	write("Messy/01 Third.flac")
	write("Messy/02 Fourth.flac")
	fx.tool.byPath[filepath.Join(root, "Messy/01 First.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Messy/01 Third.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": otherReleaseGroupMBID}

	catID := int64(7)
	job := fx.job(t, 0.99) // above confidenceReleaseGroup (0.95): both queue
	if err := fx.run(t, job, importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if len(units) != 2 || units[0].RelPath != units[1].RelPath {
		t.Fatalf("units = %+v, want 2 sharing one rel_path (test setup)", units)
	}

	workID := seedWork(t, fx)
	committer := &fakeCommitter{workID: workID}
	manual := manualCommitter(fx, committer)
	if _, err := manual.CommitHeld(t.Context(), units[0].ID); err != nil {
		t.Fatalf("CommitHeld(%d): %v", units[0].ID, err)
	}
	if _, err := manual.CommitHeld(t.Context(), units[1].ID); err != nil {
		t.Fatalf("CommitHeld(%d): %v", units[1].ID, err)
	}

	if len(committer.calls) != 2 {
		t.Fatalf("committer was called %d times, want 2: %+v", len(committer.calls), committer.calls)
	}
	// units is in ascending id order (ListUnits' own ORDER BY id), the same
	// order WALK's own splitByTrackContinuity produced its two groups in:
	// {01 First, 02 Second} first, {01 Third, 02 Fourth} second. Checking the
	// actual reconstructed file set per call (not just externalID, which
	// comes from the unit's own already-decided CandidatesJSON regardless of
	// which files got reconstructed, or fileCount, which is 2 for both
	// siblings here) is what catches the two calls being handed each other's
	// files.
	// unit.Media's own RelPath is relative to the session's source_path, as at walk time.
	if committer.calls[0].externalID != releaseGroupMBID ||
		!slices.Equal(committer.calls[0].mediaPaths, []string{"Messy/01 First.flac", "Messy/02 Second.flac"}) {
		t.Errorf("call for unit %d = %+v, want externalID=%s mediaPaths=[01 First.flac, 02 Second.flac]",
			units[0].ID, committer.calls[0], releaseGroupMBID)
	}
	if committer.calls[1].externalID != otherReleaseGroupMBID ||
		!slices.Equal(committer.calls[1].mediaPaths, []string{"Messy/01 Third.flac", "Messy/02 Fourth.flac"}) {
		t.Errorf("call for unit %d = %+v, want externalID=%s mediaPaths=[01 Third.flac, 02 Fourth.flac]",
			units[1].ID, committer.calls[1], otherReleaseGroupMBID)
	}
}

// sharedFolderSession walks a flat folder of two albums and holds both as units sharing one folder.
func sharedFolderSession(t *testing.T) (fx *fixture, units []library.Unit) {
	t.Helper()
	const otherReleaseGroupMBID = "12da0d0b-fcd0-499d-847f-d977177a2f87"
	fx = newFixture(t)
	for _, name := range []string{"01 First", "02 Second", "01 Third", "02 Fourth"} {
		writeFile(t, fx.fsys, filepath.Join(root, "Messy", name+".flac"), 200*1024)
		fx.clock.Advance(time.Minute)
	}
	fx.tool.byPath[filepath.Join(root, "Messy/01 First.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Messy/01 Third.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": otherReleaseGroupMBID}
	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
	units, _ = fx.sessions().ListUnits(t.Context(), done[0].ID)
	if len(units) != 2 || units[0].RelPath != units[1].RelPath {
		t.Fatalf("units = %+v, want 2 sharing one rel_path (test setup)", units)
	}
	return fx, units
}

// A held unit is found by the files it had, not by its place in a new split: committed in reverse order, each still gets its own.
func TestManualCommitter_CommitHeldFindsASharedFolderUnitByItsFilesInAnyOrder(t *testing.T) {
	fx, units := sharedFolderSession(t)
	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)
	for _, unit := range []library.Unit{units[1], units[0]} {
		if _, err := manual.CommitHeld(t.Context(), unit.ID); err != nil {
			t.Fatalf("CommitHeld(%d): %v", unit.ID, err)
		}
	}
	if !slices.Equal(committer.calls[0].mediaPaths, []string{"Messy/01 Third.flac", "Messy/02 Fourth.flac"}) ||
		!slices.Equal(committer.calls[1].mediaPaths, []string{"Messy/01 First.flac", "Messy/02 Second.flac"}) {
		t.Errorf("calls = %+v, want each unit its own files", committer.calls)
	}
}

// Committing one sibling by a transfer that removes its files must not make the other uncommittable.
func TestManualCommitter_CommitHeldSurvivesASiblingBeingMovedAway(t *testing.T) {
	fx, units := sharedFolderSession(t)
	for _, name := range []string{"01 First", "02 Second"} {
		if err := fx.fsys.Remove(filepath.Join(root, "Messy", name+".flac")); err != nil {
			t.Fatal(err)
		}
	}
	committer := &fakeCommitter{workID: seedWork(t, fx)}
	if _, err := manualCommitter(fx, committer).CommitHeld(t.Context(), units[1].ID); err != nil {
		t.Fatalf("CommitHeld: %v", err)
	}
	if !slices.Equal(committer.calls[0].mediaPaths, []string{"Messy/01 Third.flac", "Messy/02 Fourth.flac"}) {
		t.Errorf("mediaPaths = %v, want the second album's files", committer.calls[0].mediaPaths)
	}
}

func TestManualCommitter_CommitHeldRefusesASharedFolderUnitWhoseFileIsGone(t *testing.T) {
	fx, units := sharedFolderSession(t)
	if err := fx.fsys.Remove(filepath.Join(root, "Messy/02 Fourth.flac")); err != nil {
		t.Fatal(err)
	}
	_, err := manualCommitter(fx, &fakeCommitter{workID: seedWork(t, fx)}).CommitHeld(t.Context(), units[1].ID)
	if !errors.Is(err, importjob.ErrUnitChanged) {
		t.Errorf("err = %v, want ErrUnitChanged", err)
	}
}

func TestManualCommitter_CommitHeldRefusesASharedFolderUnitWhoseFileChangedSize(t *testing.T) {
	fx, units := sharedFolderSession(t)
	writeFile(t, fx.fsys, filepath.Join(root, "Messy/02 Fourth.flac"), 7777)
	_, err := manualCommitter(fx, &fakeCommitter{workID: seedWork(t, fx)}).CommitHeld(t.Context(), units[1].ID)
	if !errors.Is(err, importjob.ErrUnitChanged) {
		t.Errorf("err = %v, want ErrUnitChanged", err)
	}
}

// A session's own placements were already undone by a revert (ClearImportUnitPlacement
// does not touch decision, only work_id/edition_id) -- CommitHeld must not
// resurrect anything into it.
func TestManualCommitter_CommitHeldRefusesAReveredSession(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	catID := int64(7)
	job := fx.job(t, 0.99)
	if err := fx.run(t, job, importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if err := sessions.Finish(t.Context(), done[0].ID, library.ImportReverted, fx.clock.Now().Unix(), ""); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	manual := manualCommitter(fx, &fakeCommitter{})
	_, err := manual.CommitHeld(t.Context(), units[0].ID)
	if !errors.Is(err, importjob.ErrSessionReverted) {
		t.Errorf("err = %v, want ErrSessionReverted", err)
	}
}

// A session started with no category (Payload.CategoryID nil, so the job's
// own committer -- nil in every test fixture -- never places anything
// inline) reaches DONE with a COMMIT-decided, unplaced unit. PlaceUnplaced
// is what a later "assign a category" action uses to catch it up.
func TestManualCommitter_PlaceUnplacedPlacesEveryUndecidedCommitUnit(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90) // clears the threshold: COMMIT
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if units[0].Decision != library.UnitCommit || units[0].WorkID != nil {
		t.Fatalf("unit = %+v, want COMMIT-decided but unplaced (test setup)", units[0])
	}

	if err := sessions.SetCategory(t.Context(), done[0].ID, 9); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}

	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)
	placed, errs := manual.PlaceUnplaced(t.Context(), done[0].ID)
	if len(errs) != 0 {
		t.Fatalf("errs = %v, want none", errs)
	}
	if placed != 1 {
		t.Errorf("placed = %d, want 1", placed)
	}
	if len(committer.calls) != 1 || committer.calls[0].categoryID != 9 {
		t.Errorf("calls = %+v, want one call with categoryID=9", committer.calls)
	}

	updated, err := sessions.GetUnit(t.Context(), units[0].ID)
	if err != nil {
		t.Fatalf("GetUnit: %v", err)
	}
	if updated.WorkID == nil {
		t.Error("WorkID still nil after PlaceUnplaced")
	}
}

func TestManualCommitter_PlaceUnplacedRefusesWithNoCategory(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)

	manual := manualCommitter(fx, &fakeCommitter{})
	_, errs := manual.PlaceUnplaced(t.Context(), done[0].ID)
	if len(errs) != 1 || !errors.Is(errs[0], importjob.ErrSessionHasNoCategory) {
		t.Errorf("errs = %v, want one ErrSessionHasNoCategory", errs)
	}
}

// One bad unit (fakeCommitter refuses its own directory) must not stop the
// rest -- the same tolerance placeCommitted already has inline during WALK.
func TestManualCommitter_PlaceUnplacedIsBestEffortAcrossSeveralUnits(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if len(units) != 2 {
		t.Fatalf("got %d units, want 2 (test setup)", len(units))
	}
	if err := sessions.SetCategory(t.Context(), done[0].ID, 9); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}

	committer := &fakeCommitter{workID: seedWork(t, fx), errFor: map[string]error{units[0].RelPath: errors.New("no room")}}
	manual := manualCommitter(fx, committer)
	placed, errs := manual.PlaceUnplaced(t.Context(), done[0].ID)
	if placed != 1 {
		t.Errorf("placed = %d, want 1 (the other unit)", placed)
	}
	if len(errs) != 1 {
		t.Errorf("errs = %v, want exactly 1", errs)
	}
}

// The pairing revision.md 7.9 asks for: a preview run holds two confident
// units, and one call commits them both.
func TestManualCommitter_CommitAllHeldCommitsEveryUnitAPreviewHeld(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, Preview: true}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if len(units) != 2 || units[0].Decision != library.UnitQueue || units[1].Decision != library.UnitQueue {
		t.Fatalf("units = %+v, want two QUEUE (test setup)", units)
	}
	if err := sessions.SetCategory(t.Context(), done[0].ID, 9); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}

	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)
	committed, errs := manual.CommitAllHeld(t.Context(), done[0].ID, nil)
	if len(errs) != 0 {
		t.Fatalf("errs = %v, want none", errs)
	}
	if committed != 2 {
		t.Errorf("committed = %d, want 2", committed)
	}
}

func TestManualCommitter_CommitAllHeldCommitsOnlyTheNamedSubset(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, Preview: true}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if err := sessions.SetCategory(t.Context(), done[0].ID, 9); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}

	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)
	committed, errs := manual.CommitAllHeld(t.Context(), done[0].ID, []int64{units[1].ID})
	if len(errs) != 0 {
		t.Fatalf("errs = %v, want none", errs)
	}
	if committed != 1 {
		t.Fatalf("committed = %d, want 1", committed)
	}

	left, err := sessions.GetUnit(t.Context(), units[0].ID)
	if err != nil {
		t.Fatalf("GetUnit: %v", err)
	}
	if left.WorkID != nil {
		t.Error("the unit that was not named got committed anyway")
	}
}

func TestManualCommitter_CommitAllHeldRefusesWithNoCategory(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, Preview: true}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)

	manual := manualCommitter(fx, &fakeCommitter{})
	_, errs := manual.CommitAllHeld(t.Context(), done[0].ID, nil)
	if len(errs) != 1 || !errors.Is(errs[0], importjob.ErrSessionHasNoCategory) {
		t.Errorf("errs = %v, want one ErrSessionHasNoCategory", errs)
	}
}

// A bulk commit's choice moves every unit to the chosen library, leaves the excluded ones held and carries the monitoring.
func TestManualCommitter_CommitAllHeldAppliesTheChoice(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, Preview: true}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)

	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer).With(importjob.Choice{
		CategoryID: 9, Monitor: batch.MonitorFuture, ExcludedIDs: []int64{units[0].ID},
	})
	committed, errs := manual.CommitAllHeld(t.Context(), done[0].ID, nil)
	if len(errs) != 0 || committed != 1 {
		t.Fatalf("committed = %d, errs = %v, want one and none", committed, errs)
	}
	if len(committer.calls) != 1 || committer.calls[0].categoryID != 9 || committer.calls[0].monitor != batch.MonitorFuture {
		t.Errorf("calls = %+v, want one into library 9 monitoring what comes later", committer.calls)
	}
	left, err := sessions.GetUnit(t.Context(), units[0].ID)
	if err != nil {
		t.Fatalf("GetUnit: %v", err)
	}
	if left.WorkID != nil || left.CategoryID != nil {
		t.Errorf("excluded unit = %+v, want it untouched", left)
	}
}

// A unit that already committed is not an error to skip -- only QUEUE units
// have a held decision to override.
func TestManualCommitter_CommitAllHeldSkipsAUnitThatIsNotQueued(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90) // no preview: the unit clears the threshold and is COMMIT
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	if err := sessions.SetCategory(t.Context(), done[0].ID, 9); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}

	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)
	committed, errs := manual.CommitAllHeld(t.Context(), done[0].ID, nil)
	if len(errs) != 0 {
		t.Fatalf("errs = %v, want none", errs)
	}
	if committed != 0 {
		t.Errorf("committed = %d, want 0 -- a COMMIT unit has no held decision to override", committed)
	}
	if len(committer.calls) != 0 {
		t.Errorf("the committer ran %d times, want 0", len(committer.calls))
	}
}

// "Identify as...": the album a person names is placed instead of the unit's own top candidate, with the same
// placement a stated identifier gets.
func TestManualCommitter_CommitHeldAsPlacesTheNamedAlbumNotTheTopCandidate(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 || units[0].Decision != library.UnitQueue {
		t.Fatalf("units = %+v, %v, want one QUEUE unit", units, err)
	}

	committer := &fakeCommitter{workID: seedWork(t, fx)}
	manual := manualCommitter(fx, committer)
	const chosen = "11111111-2222-3333-4444-555555555555"
	if _, err := manual.CommitHeldAs(t.Context(), units[0].ID, "musicbrainz:release-group", chosen); err != nil {
		t.Fatalf("CommitHeldAs: %v", err)
	}
	if len(committer.calls) != 1 || committer.calls[0].externalID != chosen {
		t.Fatalf("calls = %+v, want one placement as %s, not as the file's own %s", committer.calls, chosen, releaseGroupMBID)
	}
}

// heldImporter is a media type's own importer that records what it is asked to place by hand.
type heldImporter struct {
	workID   int64
	requests []batch.HeldRequest
}

func (h *heldImporter) ImportBatch(context.Context, batch.Request) (batch.Result, error) {
	return batch.Result{}, errors.New("not used")
}

func (h *heldImporter) CommitHeld(_ context.Context, request batch.HeldRequest) (library.Placement, error) {
	h.requests = append(h.requests, request)
	return library.Placement{WorkID: h.workID}, nil
}

// A library whose type brings its own importer (TV) has its held units placed by that importer, never by music's.
func TestManualCommitter_AHeldUnitOfALibraryWithItsOwnImporterGoesToThatImporter(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, fx.fsys, filepath.Join(root, "Show/Season 1/Show S01E01.mkv"), 31<<20)
	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{
		SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 || units[0].Decision != library.UnitQueue {
		t.Fatalf("units = %+v, %v, want one QUEUE unit", units, err)
	}

	committer := &fakeCommitter{}
	own := &heldImporter{workID: seedWork(t, fx)}
	musicImporter := music.NewImporter(music.ImporterConfig{Tool: fx.tool, Committer: committer})
	manual := importjob.NewManualCommitter(fx.fsys, sessions, library.NewPacks(fx.store), func(categoryID int64) batch.Importer {
		if categoryID != catID {
			return musicImporter
		}
		return own
	})
	// Commit anyway on a unit matched to no work names its top-ranked candidate.
	guesses := library.CandidatesJSON([]model.Identification{
		{Strategy: "parse", ExternalID: &model.ExternalID{Provider: "tvdb", ExternalID: "77"}, Confidence: 0.6},
		{Strategy: "parse", ExternalID: &model.ExternalID{Provider: "tvdb", ExternalID: "78"}, Confidence: 0.5},
	})
	requeue := func() {
		t.Helper()
		if err := sessions.SetUnitDecisions(t.Context(), done[0].ID, []library.UnitDecision{{UnitID: units[0].ID, Decision: library.UnitQueue, CandidatesJSON: guesses}}); err != nil {
			t.Fatal(err)
		}
	}
	requeue()
	if _, err := manual.CommitHeld(t.Context(), units[0].ID); err != nil {
		t.Fatalf("CommitHeld: %v", err)
	}
	requeue()
	if _, err := manual.CommitHeldAs(t.Context(), units[0].ID, "tvdb", "1234"); err != nil {
		t.Fatalf("CommitHeldAs: %v", err)
	}
	if len(committer.calls) != 0 || len(own.requests) != 2 {
		t.Fatalf("music's committer was called %d times and the own importer %d; want 0 and 2", len(committer.calls), len(own.requests))
	}
	if guessed := own.requests[0].As; guessed == nil || *guessed != (batch.Named{Provider: "tvdb", ExternalID: "77"}) {
		t.Errorf("commit anyway asked for %+v, want the top candidate tvdb 77", guessed)
	}
	request := own.requests[1]
	paths := make([]string, len(request.Unit.Media))
	for index, file := range request.Unit.Media {
		paths[index] = file.RelPath
	}
	if request.SourcePath != root || request.CategoryID != catID || request.As == nil || *request.As != (batch.Named{Provider: "tvdb", ExternalID: "1234"}) ||
		!slices.Equal(paths, []string{"Show/Season 1/Show S01E01.mkv"}) {
		t.Errorf("request = %+v with files %v; want the named series and the file named from the session's source", request, paths)
	}
	updated, err := sessions.GetUnit(t.Context(), units[0].ID)
	if err != nil || updated.Decision != library.UnitCommit || updated.WorkID == nil || *updated.WorkID != own.workID {
		t.Errorf("unit = %+v, %v; want COMMIT on work %d", updated, err, own.workID)
	}

	requeue()
	pairs := []batch.Pair{{RelPath: "Show/Season 1/Show S01E01.mkv", Disc: 1, Track: 2}}
	named := batch.Named{Provider: "tvdb", ExternalID: "1234"}
	if _, err := manual.CommitHeldPaired(t.Context(), units[0].ID, named, "rel", pairs); !errors.Is(err, batch.ErrNoPairing) {
		t.Errorf("err = %v; a type without a matcher would place every file, so it takes no pairs", err)
	}
	matching := pairingHeldImporter{heldImporter: own}
	manual = importjob.NewManualCommitter(fx.fsys, sessions, library.NewPacks(fx.store), func(int64) batch.Importer { return matching })
	if _, err := manual.CommitHeldPaired(t.Context(), units[0].ID, named, "rel", pairs); err != nil {
		t.Fatalf("CommitHeldPaired: %v", err)
	}
	if paired := own.requests[2]; paired.ReleaseID != "rel" || !slices.Equal(paired.Pairs, pairs) {
		t.Errorf("request release = %q, pairs = %v; want the person's own pairing", paired.ReleaseID, paired.Pairs)
	}
	// A unit held with its work has its files in the library already.
	if err := sessions.SetUnitDecisions(t.Context(), done[0].ID, []library.UnitDecision{{UnitID: units[0].ID, Decision: library.UnitQueue, WorkID: &own.workID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := manual.CommitHeldPaired(t.Context(), units[0].ID, named, "rel", pairs); !errors.Is(err, batch.ErrNoPairing) {
		t.Errorf("err = %v; pairing a unit with a work would place its files a second time", err)
	}
	if _, err := manual.Pairing(t.Context(), units[0].ID, &named, false); !errors.Is(err, batch.ErrNoPairing) {
		t.Errorf("Pairing err = %v, want none for a unit with a work", err)
	}
}

type pairingHeldImporter struct {
	*heldImporter
	batch.Pairer
}

// "Commit anyway" on a guess below its library's floor is refused by the import itself, whichever type the library is;
// a person naming the work is never held to it.
func TestManualCommitter_CommitAnywayRefusesAGuessBelowTheLibrarysFloor(t *testing.T) {
	fx := newFixture(t)
	writeFile(t, fx.fsys, filepath.Join(root, "Show/Season 1/Show S01E01.mkv"), 31<<20)
	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 {
		t.Fatalf("units = %+v, %v", units, err)
	}
	own := &heldImporter{workID: seedWork(t, fx)}
	manual := importjob.NewManualCommitter(fx.fsys, sessions, library.NewPacks(fx.store), func(int64) batch.Importer { return own }).
		WithGuessFloor(func(categoryID int64) float64 { return map[int64]float64{catID: 0.75}[categoryID] })
	guesses := library.CandidatesJSON([]model.Identification{{Strategy: "parse", ExternalID: &model.ExternalID{Provider: "tvdb", ExternalID: "77"}, Confidence: 0.74}})
	requeue := func() {
		t.Helper()
		if err := sessions.SetUnitDecisions(t.Context(), done[0].ID, []library.UnitDecision{{UnitID: units[0].ID, Decision: library.UnitQueue, CandidatesJSON: guesses}}); err != nil {
			t.Fatal(err)
		}
	}
	requeue()
	if _, err := manual.CommitHeld(t.Context(), units[0].ID); !errors.Is(err, batch.ErrGuessTooWeak) || len(own.requests) != 0 {
		t.Fatalf("commit anyway at 0.74: %v with %d requests, want batch.ErrGuessTooWeak and the type never asked", err, len(own.requests))
	}
	if _, err := manual.CommitHeldAs(t.Context(), units[0].ID, "tvdb", "77"); err != nil || len(own.requests) != 1 {
		t.Fatalf("identify as: %v with %d requests, want it placed", err, len(own.requests))
	}
}

// A held loose file is placed from the folder it lies in, itself alone.
func TestManualCommitter_CommitHeldPlacesALooseFileAlone(t *testing.T) {
	fx := newFixture(t, "One.flac", "Two.flac")
	loose := filepath.Join(root, "One.flac")
	fx.tool.byPath[loose] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	catID := int64(7)
	if err := fx.run(t, fx.job(t, 0.99), importjob.Payload{SourcePath: loose, Origin: library.ImportOriginWatched, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("List: %v, %+v", err, done)
	}
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 || units[0].Decision != library.UnitQueue {
		t.Fatalf("units = %+v, %v, want one QUEUE unit", units, err)
	}
	committer := &fakeCommitter{workID: seedWork(t, fx)}
	if _, err := manualCommitter(fx, committer).CommitHeld(t.Context(), units[0].ID); err != nil {
		t.Fatalf("CommitHeld: %v", err)
	}
	if call := committer.calls[0]; call.sourceRoot != root || !slices.Equal(call.mediaPaths, []string{"One.flac"}) {
		t.Errorf("call = %+v, want the one file below %s", call, root)
	}
}

// A correction speaks for the release folder an import was of, never for the place the releases lie in.
func TestManualCommitter_LearnsNoNameOfThePlaceAReleaseLiesIn(t *testing.T) {
	for name, tc := range map[string]struct {
		source, file string
		wantSource   bool
	}{
		"a folder holding the release": {"own2", "Artist.Album.2019/01 one.flac", false},
		"the release folder itself":    {"Artist.Album.2019", "01.flac", true},
		"a release deeper in one":      {"Artist.Box.2019", "Artist.Album.2018/01.flac", false},
		"a place holding a lone file":  {"own2", "01.flac", false},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t, tc.source+"/"+tc.file)
			source := filepath.Join(root, tc.source)
			fx.tool.byPath[filepath.Join(source, tc.file)] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
			category := int64(7)
			payload := importjob.Payload{SourcePath: source, Origin: library.ImportOriginManual, CategoryID: &category}
			if err := fx.run(t, fx.job(t, 0.99), payload); err != nil {
				t.Fatalf("Run: %v", err)
			}
			done, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
			units, _ := fx.sessions().ListUnits(t.Context(), done[0].ID)
			var taught []string
			manual := manualCommitter(fx, &fakeCommitter{workID: seedWork(t, fx)}).
				WithTaught(func(_ context.Context, teaching library.Teaching) { taught = teaching.Names })
			if _, err := manual.CommitHeld(t.Context(), units[0].ID); err != nil {
				t.Fatalf("CommitHeld: %v", err)
			}
			if got := slices.Contains(taught, tc.source); got != tc.wantSource {
				t.Errorf("taught %q: the source named = %v, want %v", taught, got, tc.wantSource)
			}
		})
	}
}

// A unit a bulk placing could not take says why on itself, and the rest are placed.
func TestManualCommitter_CommitAllHeldKeepsWhyAUnitWasNotPlaced(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] = mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	if err := fx.run(t, fx.job(t, 0.90), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, Preview: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	done, _ := sessions.List(t.Context(), library.ImportDone, false)
	units, _ := sessions.ListUnits(t.Context(), done[0].ID)
	if err := sessions.SetCategory(t.Context(), done[0].ID, 9); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}
	committer := &fakeCommitter{workID: seedWork(t, fx), errFor: map[string]error{units[0].RelPath: batch.ErrNothingToPlace}}
	committed, errs := manualCommitter(fx, committer).CommitAllHeld(t.Context(), done[0].ID, nil)
	if committed != 1 || len(errs) != 1 {
		t.Fatalf("committed %d with errors %v, want one of each", committed, errs)
	}
	refused, err := sessions.GetUnit(t.Context(), units[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if refused.Decision != library.UnitQueue || refused.Reason != "REFUSED|nothing_new|" || refused.CandidatesJSON != units[0].CandidatesJSON {
		t.Errorf("unit = %+v, want it still held with why", refused)
	}
}
