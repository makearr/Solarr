package poll_test

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
)

// pairingImporter places whatever it is asked to as workID and records the files it was given.
type pairingImporter struct {
	batch.Importer
	batch.Pairer
	workID int64
	placed []string
	// worse are files the library takes none of: it holds better ones.
	worse []string
}

func (p *pairingImporter) MatchUnits(context.Context, batch.MatchRequest) []batch.UnitMatch {
	return nil
}

func (p *pairingImporter) CommitHeld(_ context.Context, request batch.HeldRequest) (library.Placement, error) {
	var asked []string
	for _, pair := range request.Pairs {
		asked = append(asked, pair.RelPath)
	}
	if len(request.Pairs) == 0 {
		for _, file := range request.Unit.Media {
			asked = append(asked, file.RelPath)
		}
	}
	taken := slices.DeleteFunc(asked, func(file string) bool { return slices.Contains(p.worse, file) })
	p.placed = append(p.placed, taken...)
	return library.Placement{WorkID: p.workID, SourceRels: taken}, nil
}

type heldAlbum struct {
	e        *env
	sent     library.Acquisition
	session  int64
	unit     int64
	importer *pairingImporter
	manual   importjob.ManualCommitter
}

// newHeldAlbum is a usenet download of three tracks, held for a person, in a client that removes what is completed.
func newHeldAlbum(t *testing.T) heldAlbum {
	t.Helper()
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	const folder = "/downloads/complete/Heka-Zanuvode"
	for _, name := range []string{"01.flac", "02.flac", "03.flac"} {
		file, err := e.fsys.Create(folder + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(make([]byte, 2<<20)); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	category := int64(1)
	sessionID, err := e.sessions.Create(t.Context(), library.NewSession{
		SourcePath: folder, Origin: library.ImportOriginAcquisition, AcquisitionID: &sent.ID, CategoryID: &category, Threshold: 0.9, StartedAt: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	units, err := e.sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: "", Shape: library.UnitSet, FileCount: 3, Bytes: 6 << 20, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sessions.Finish(t.Context(), sessionID, library.ImportDone, 3, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.acquisitions.SetState(t.Context(), sent.ID, poll.StateImporting, "", 3); err != nil {
		t.Fatal(err)
	}
	item, err := library.NewDesired(e.store).Get(t.Context(), *sent.DesiredItemID)
	if err != nil {
		t.Fatal(err)
	}
	e.client.downloads = nil
	importer := &pairingImporter{workID: item.WorkID}
	manual := importjob.NewManualCommitter(e.fsys, e.sessions, library.NewPacks(e.store), func(int64) batch.Importer { return importer })
	return heldAlbum{e: e, sent: sent, session: sessionID, unit: units[0], importer: importer, manual: manual}
}

func (h heldAlbum) pair(t *testing.T, unit int64, files ...string) {
	t.Helper()
	pairs := make([]batch.Pair, len(files))
	for index, file := range files {
		pairs[index] = batch.Pair{RelPath: file, Disc: 1, Track: index + 1}
	}
	if _, err := h.manual.CommitHeldPaired(t.Context(), unit, batch.Named{Provider: "musicbrainz:release-group", ExternalID: "abc"}, "rel", pairs); err != nil {
		t.Fatalf("CommitHeldPaired: %v", err)
	}
}

// held is the session's one unit still waiting, with the files it holds.
func (h heldAlbum) held(t *testing.T) (library.Unit, []string) {
	t.Helper()
	units, err := h.e.sessions.ListUnits(t.Context(), h.session)
	if err != nil {
		t.Fatal(err)
	}
	var waiting []library.Unit
	for _, unit := range units {
		if unit.Decision == library.UnitQueue {
			waiting = append(waiting, unit)
		}
	}
	if len(waiting) != 1 {
		t.Fatalf("waiting units = %+v, want one", waiting)
	}
	media, err := h.e.sessions.ListUnitMedia(t.Context(), waiting[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(media))
	for index, file := range media {
		names[index] = file.RelPath
	}
	return waiting[0], names
}

func (h heldAlbum) wantKept(t *testing.T) {
	t.Helper()
	h.e.run(t)
	if got := h.e.state(t, h.sent.ID); got.State != poll.StateImporting || got.LastError != poll.WaitingForReview || len(h.e.client.removed) != 0 {
		t.Fatalf("= %s %q, removed %v; want IMPORTING waiting for review, nothing removed", got.State, got.LastError, h.e.client.removed)
	}
}

func (h heldAlbum) wantCleanedOnce(t *testing.T) {
	t.Helper()
	h.e.run(t)
	h.e.run(t)
	if got := h.e.state(t, h.sent.ID); got.State != poll.StateCleaned || !slices.Equal(h.e.client.removed, []string{"nzo-1+files"}) {
		t.Fatalf("= %s %q, removed %v; want CLEANED and removed once", got.State, got.LastError, h.e.client.removed)
	}
}

// Files a person left unpaired stay held, however often the rest are paired, and the download goes once all are placed.
func TestPoll_FilesLeftOutOfAPairingKeepTheDownload(t *testing.T) {
	h := newHeldAlbum(t)
	h.pair(t, h.unit, "01.flac")
	h.wantKept(t)
	rest, files := h.held(t)
	if rest.Reason != library.UnitReasonUnpaired || rest.FileCount != 2 || rest.Bytes != 4<<20 || !slices.Equal(files, []string{"02.flac", "03.flac"}) {
		t.Fatalf("rest = %+v with %v", rest, files)
	}
	if placed, err := h.e.sessions.GetUnit(t.Context(), h.unit); err != nil || placed.FileCount != 1 || placed.Bytes != 2<<20 {
		t.Fatalf("placed unit = %+v, %v; want one file of 2 MiB", placed, err)
	}
	if committed, errs := h.manual.CommitAllHeld(t.Context(), h.session, nil); committed != 0 || len(errs) != 0 {
		t.Fatalf("CommitAllHeld = %d, %v; files left out are not placed in bulk", committed, errs)
	}
	h.pair(t, rest.ID, "02.flac")
	h.wantKept(t)
	last, files := h.held(t)
	if !slices.Equal(files, []string{"03.flac"}) {
		t.Fatalf("after the second pairing held %v, want 03.flac", files)
	}
	h.pair(t, last.ID, "03.flac")
	h.wantCleanedOnce(t)
	if !slices.Equal(h.importer.placed, []string{"01.flac", "02.flac", "03.flac"}) {
		t.Errorf("placed = %v, want each file once", h.importer.placed)
	}
}

func TestPoll_APairingOfEveryFileCleansUp(t *testing.T) {
	h := newHeldAlbum(t)
	h.pair(t, h.unit, "01.flac", "02.flac", "03.flac")
	h.wantCleanedOnce(t)
}

// Even a download already counted as imported is not removed while files left out of a pairing are held.
func TestPoll_UnpairedFilesStayWithAnImportedDownload(t *testing.T) {
	h := newHeldAlbum(t)
	h.pair(t, h.unit, "01.flac")
	// A client that removes once it has seeded enough sweeps imported downloads, past the check for waiting units.
	h.e.seedRatio = 1
	if err := h.e.acquisitions.SetState(t.Context(), h.sent.ID, poll.StateImported, "", 4); err != nil {
		t.Fatal(err)
	}
	h.e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, Ratio: 2}}
	h.e.run(t)
	if len(h.e.client.removed) != 0 {
		t.Errorf("removed %v, want nothing removed", h.e.client.removed)
	}
}

// Dismissing is the person's word that the rest may go with the download.
func TestPoll_DismissedUnpairedFilesEndTheWait(t *testing.T) {
	h := newHeldAlbum(t)
	if err := h.manual.DismissUnpaired(t.Context(), h.unit); err == nil {
		t.Fatal("dismissed a unit no pairing left out")
	}
	h.pair(t, h.unit, "01.flac")
	h.wantKept(t)
	rest, _ := h.held(t)
	if err := h.manual.DismissUnpaired(t.Context(), rest.ID); err != nil {
		t.Fatalf("DismissUnpaired: %v", err)
	}
	h.wantCleanedOnce(t)
}

// A file paired, or committed whole, that is no better than the library's own is not placed, so it keeps the download.
func TestPoll_AFileTheLibraryDidNotTakeKeepsTheDownload(t *testing.T) {
	for name, place := range map[string]func(t *testing.T, h heldAlbum){
		"paired": func(t *testing.T, h heldAlbum) { h.pair(t, h.unit, "01.flac", "02.flac", "03.flac") },
		"committed whole": func(t *testing.T, h heldAlbum) {
			if _, err := h.manual.CommitHeldAs(t.Context(), h.unit, "musicbrainz:release-group", "abc"); err != nil {
				t.Fatalf("CommitHeldAs: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHeldAlbum(t)
			h.importer.worse = []string{"02.flac"}
			place(t, h)
			h.wantKept(t)
			if rest, files := h.held(t); rest.Reason != library.UnitReasonUnpaired || !slices.Equal(files, []string{"02.flac"}) {
				t.Errorf("held %+v with %v, want 02.flac", rest, files)
			}
		})
	}
}

// Moving left-out files to another library keeps them left out: no bulk commit, still dismissible.
func TestPoll_MovedLeftOutFilesStayLeftOut(t *testing.T) {
	h := newHeldAlbum(t)
	h.pair(t, h.unit, "01.flac")
	rest, _ := h.held(t)
	if err := h.manual.MoveUnit(t.Context(), rest.ID, 2); err != nil {
		t.Fatalf("MoveUnit: %v", err)
	}
	moved, _ := h.held(t)
	if moved.Reason != library.UnitReasonUnpaired || moved.CategoryID == nil || *moved.CategoryID != 2 {
		t.Fatalf("moved = %+v, want left out, in library 2", moved)
	}
	if committed, errs := h.manual.CommitAllHeld(t.Context(), h.session, nil); committed != 0 || len(errs) != 0 {
		t.Fatalf("CommitAllHeld = %d, %v", committed, errs)
	}
	if err := h.manual.DismissUnpaired(t.Context(), rest.ID); err != nil {
		t.Fatalf("DismissUnpaired: %v", err)
	}
	h.wantCleanedOnce(t)
}
