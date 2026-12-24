package poll_test

import (
	"context"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/db/library"
)

const jobDir = "/downloads/complete/Heka.Zanuvode-GRP"

func (e *env) libraryRoots(context.Context) (map[int64]string, error) {
	if e.roots != nil {
		return e.roots, nil
	}
	return map[int64]string{1: "/music"}, nil
}

// recycle stands in for the recycle bin: it notes the file and takes it off the disk.
func (e *env) recycle(_ context.Context, _ *int64, _, file string) error {
	if err := e.fsys.Remove(file); err != nil {
		return err
	}
	e.recycled = append(e.recycled, file)
	return nil
}

func (e *env) write(t *testing.T, file, content string) {
	t.Helper()
	if err := e.fsys.MkdirAll(path.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	handle, err := e.fsys.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
}

func (e *env) exists(file string) bool {
	_, err := e.fsys.Lstat(file)
	return err == nil
}

// imported is a finished SABnzbd download whose sources are each in the library under /music, linked.
func imported(t *testing.T, e *env, title, dir string, sources ...string) library.Acquisition {
	t.Helper()
	e.client.leaves = true
	sent := e.send(t, "nzo-1")
	if _, err := e.store.WriteDB().ExecContext(t.Context(), "UPDATE acquisition SET candidate_title = ? WHERE id = ?", title, sent.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.acquisitions.SetPath(t.Context(), sent.ID, dir, 2); err != nil {
		t.Fatal(err)
	}
	var placed []library.PhysicalFile
	for _, source := range sources {
		e.write(t, source, "content of "+path.Base(source))
		if err := e.fsys.MkdirAll("/music", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := e.fsys.Link(source, "/music/"+path.Base(source)); err != nil {
			t.Fatal(err)
		}
		info, err := e.fsys.Stat(source)
		if err != nil {
			t.Fatal(err)
		}
		quick, err := library.QuickHash(e.fsys, source, info.Size)
		if err != nil {
			t.Fatal(err)
		}
		placed = append(placed, library.PhysicalFile{RelPath: path.Base(source), SizeBytes: info.Size, QuickHash: quick, FirstSeenAt: e.clock.Now()})
	}
	registered, err := library.NewPhysical(e.store).RegisterBatch(t.Context(), 1, placed)
	if err != nil {
		t.Fatal(err)
	}
	_, unitID := e.finishImport(t, sent, false, library.UnitCommit)
	item, err := library.NewDesired(e.store).Get(t.Context(), *sent.DesiredItemID)
	if err != nil {
		t.Fatal(err)
	}
	placement := library.Placement{WorkID: item.WorkID}
	for _, file := range registered {
		placement.MediaObjectIDs = append(placement.MediaObjectIDs, file.MediaObjectID)
		placement.LibraryPathIDs = append(placement.LibraryPathIDs, file.LibraryPathID)
	}
	if err := e.sessions.RecordPlacement(t.Context(), unitID, placement); err != nil {
		t.Fatal(err)
	}
	return sent
}

func (e *env) cleaned(t *testing.T, sent library.Acquisition, note string) {
	t.Helper()
	got := e.state(t, sent.ID)
	if got.State != poll.StateCleaned {
		t.Errorf("state %s, want CLEANED", got.State)
	}
	if (note == "") != (got.LastError == "") || !strings.Contains(got.LastError, note) {
		t.Errorf("note %q, want %q", got.LastError, note)
	}
}

func TestPoll_WhatAClientLeavesIsTidied(t *testing.T) {
	e := newEnv(t)
	sent := imported(t, e, "Heka Zanuvode GRP", jobDir, jobDir+"/one.mkv", jobDir+"/CD2/two.flac")
	for _, junk := range []string{"a.nfo", "a.txt", "a.sfv", "a.srr", "a.url", "Screens/1.png", "Sample/s.mkv", "one-sample.mkv"} {
		e.write(t, jobDir+"/"+junk, "x")
	}
	e.run(t)

	e.cleaned(t, sent, "")
	if e.exists(jobDir) || len(e.recycled) != 10 {
		t.Errorf("folder there %t, recycled %v", e.exists(jobDir), e.recycled)
	}
	for _, copyPath := range []string{"/music/one.mkv", "/music/two.flac"} {
		if info, err := e.fsys.Stat(copyPath); err != nil || info.Size == 0 {
			t.Errorf("linked library copy %s: %v", copyPath, err)
		}
	}
}

// Tags are filled into a copied file seconds after its import, and the download client is asked up to a minute later.
func TestPoll_AFileTaggedSinceItsImportStillTellsItsDownload(t *testing.T) {
	e := newEnv(t)
	source := jobDir + "/one.flac"
	sent := imported(t, e, "Heka Zanuvode GRP", jobDir, source)
	if err := e.fsys.Remove("/music/one.flac"); err != nil {
		t.Fatal(err)
	}
	tagged := "tags and the content of one.flac"
	e.write(t, "/music/one.flac", tagged)
	units, err := e.sessions.ListForAcquisition(t.Context(), sent.ID)
	if err != nil {
		t.Fatal(err)
	}
	placed, err := e.sessions.UnitFiles(t.Context(), units[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, files := range placed {
		if err := library.NewTagWriteback(e.store).Rehash(t.Context(), files[0].MediaObjectID, int64(len(tagged)), "tagged"); err != nil {
			t.Fatal(err)
		}
	}
	e.run(t)

	e.cleaned(t, sent, "")
	if e.exists(jobDir) || !slices.Equal(e.recycled, []string{source}) {
		t.Errorf("folder there %t, recycled %v, want the source alone", e.exists(jobDir), e.recycled)
	}
	if !e.exists("/music/one.flac") {
		t.Error("the library's copy is gone")
	}
}

func TestPoll_WhatWasNotImportedStaysWithItsFolder(t *testing.T) {
	e := newEnv(t)
	sent := imported(t, e, "Heka Zanuvode GRP", jobDir, jobDir+"/one.mkv")
	kept := []string{
		"unknown.mkv", "other.flac", "booklet.pdf", "rest.r00", "data.bin",
		// A sample no smaller than the feature is not one.
		"big-sample.mkv",
	}
	for _, file := range kept {
		e.write(t, jobDir+"/"+file, strings.Repeat("y", 40))
	}
	if err := e.fsys.Symlink("/music", jobDir+"/linked"); err != nil {
		t.Fatal(err)
	}
	// A link stays even under a junk name.
	if err := e.fsys.Symlink("/music/one.mkv", jobDir+"/linked.nfo"); err != nil {
		t.Fatal(err)
	}
	e.run(t)

	e.cleaned(t, sent, "not imported: big-sample.mkv, booklet.pdf, data.bin and 5 more")
	if !slices.Equal(e.recycled, []string{jobDir + "/one.mkv"}) {
		t.Errorf("recycled %v, want the imported file alone", e.recycled)
	}
	for _, file := range kept {
		if !e.exists(jobDir + "/" + file) {
			t.Errorf("%s is gone", file)
		}
	}
}

func TestPoll_WhatIsNotMediaGoesWithTheImport(t *testing.T) {
	e := newEnv(t)
	sent := imported(t, e, "Heka Zanuvode GRP", jobDir, jobDir+"/one.mkv")
	for _, file := range []string{"cover.jpg", "Art/back.PNG", "a.cue", "a.m3u", "a.log", "a.nfo", "a.srt", "a.par2"} {
		e.write(t, jobDir+"/"+file, strings.Repeat("y", 40))
	}
	e.run(t)

	e.cleaned(t, sent, "")
	if e.exists(jobDir) || len(e.recycled) != 9 {
		t.Errorf("folder there %t, recycled %v", e.exists(jobDir), e.recycled)
	}
}

func TestPoll_ASingleFileDownloadLosesThatFileAlone(t *testing.T) {
	e := newEnv(t)
	sent := imported(t, e, "Heka Zanuvode GRP", "/downloads/complete/one.mkv", "/downloads/complete/one.mkv")
	e.write(t, "/downloads/complete/other.nfo", "x")
	e.run(t)

	e.cleaned(t, sent, "")
	if !slices.Equal(e.recycled, []string{"/downloads/complete/one.mkv"}) || !e.exists("/downloads/complete/other.nfo") {
		t.Errorf("recycled %v", e.recycled)
	}
}

// Each guard alone leaves the whole folder, with a note saying why.
func TestPoll_AFolderThatIsNotSafeToTidyIsLeft(t *testing.T) {
	for name, test := range map[string]struct {
		title, dir, note string
		spoil            func(t *testing.T, e *env)
	}{
		"not named after the release": {title: "Other Release", dir: jobDir, note: "not named after the release"},
		"a category folder":           {title: "Heka Zanuvode GRP", dir: "/downloads/complete", note: "not named after the release"},
		"another download's": {title: "Heka Zanuvode GRP", dir: jobDir, note: "another download", spoil: func(t *testing.T, e *env) {
			other := e.send(t, "nzo-2")
			if err := e.acquisitions.SetPath(t.Context(), other.ID, jobDir+"/CD2", 2); err != nil {
				t.Fatal(err)
			}
		}},
		"a library inside": {title: "music", dir: "/music", note: "outside every download folder"},
		"reached through a link": {title: "Heka Zanuvode GRP", dir: "/downloads/linked/Heka.Zanuvode-GRP", note: "a link leads to it",
			spoil: func(t *testing.T, e *env) {
				if err := e.fsys.Symlink("/downloads/complete", "/downloads/linked"); err != nil {
					t.Fatal(err)
				}
			}},
		"a library copy gone": {title: "Heka Zanuvode GRP", dir: jobDir, note: "a library copy could not be verified",
			spoil: func(t *testing.T, e *env) {
				if err := e.fsys.Remove("/music/one.mkv"); err != nil {
					t.Fatal(err)
				}
			}},
		"a library copy of another size": {title: "Heka Zanuvode GRP", dir: jobDir, note: "a library copy could not be verified",
			spoil: func(t *testing.T, e *env) {
				if err := e.fsys.Remove("/music/one.mkv"); err != nil {
					t.Fatal(err)
				}
				e.write(t, "/music/one.mkv", "cut")
			}},
		"nothing matches the library": {title: "Heka Zanuvode GRP", dir: jobDir, note: "none of them is a file the library holds",
			spoil: func(t *testing.T, e *env) {
				if err := e.fsys.Remove(jobDir + "/one.mkv"); err != nil {
					t.Fatal(err)
				}
				e.write(t, jobDir+"/one.mkv", "CONTENT OF one.mkv")
			}},
		"read only": {title: "Heka Zanuvode GRP", dir: jobDir, note: "permission denied", spoil: func(_ *testing.T, e *env) {
			e.fsys.SetWriteDenied(jobDir, true)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			source := jobDir + "/one.mkv"
			sent := imported(t, e, test.title, jobDir, source)
			if err := e.acquisitions.SetPath(t.Context(), sent.ID, test.dir, 2); err != nil {
				t.Fatal(err)
			}
			e.write(t, jobDir+"/a.nfo", "x")
			if test.spoil != nil {
				test.spoil(t, e)
			}
			e.run(t)
			e.run(t)

			e.cleaned(t, sent, test.note)
			if len(e.recycled) != 0 || !e.exists(jobDir+"/a.nfo") || !e.exists(source) {
				t.Errorf("recycled %v, want nothing touched", e.recycled)
			}
		})
	}
}

// A download folder inside a library folder is a misconfiguration nothing is deleted in.
func TestPoll_AnOverlappingLibraryFolderStopsTidying(t *testing.T) {
	e := newEnv(t)
	sent := imported(t, e, "Heka Zanuvode GRP", jobDir, jobDir+"/one.mkv")
	e.roots = map[int64]string{1: "/music", 2: jobDir + "/kept"}
	e.run(t)
	e.cleaned(t, sent, "a library folder overlaps it")
}

func TestPoll_AClientThatRemovesItsFilesIsLeftToIt(t *testing.T) {
	e := newEnv(t)
	sent := imported(t, e, "Heka Zanuvode GRP", jobDir, jobDir+"/one.mkv")
	e.client.leaves = false
	e.run(t)
	e.cleaned(t, sent, "")
	if len(e.recycled) != 0 {
		t.Errorf("recycled %v", e.recycled)
	}
}
