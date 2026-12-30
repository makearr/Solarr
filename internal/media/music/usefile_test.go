package music_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

const borrowedBytes = 4 << 20

// oneFileTool reads the same tags for every file and recognises nothing.
type oneFileTool struct{ mediatool.Tool }

func (oneFileTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for i, file := range paths {
		probes[i] = mediatool.Probe{
			Path: file, Tags: mediatool.Tags{"title": "Glass Meridian", "tracknumber": "1", "album": "Old Sampler", "albumartist": "Mirela Tovan"},
			Measured: mediatool.Measured{AudioCodec: "mp3", Duration: 200 * time.Second},
		}
	}
	return probes, nil
}

type oneAlbum struct{ music.AlbumLookup }

func (oneAlbum) Album(context.Context, musicbrainz.Priority, string, string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	return musicbrainz.ReleaseGroup{
		MBID: "rg-meridian", Title: "Quiet Meridian", PrimaryType: "Album",
		ArtistCredit: []musicbrainz.ArtistCredit{{Name: "Mirela Tovan", ArtistName: "Mirela Tovan"}},
	}, musicbrainz.Release{MBID: "rel-meridian", Date: "2015", Media: []musicbrainz.Medium{{Position: 1, Tracks: []musicbrainz.Track{
		{Position: 1, Title: "Glass Meridian", DurationMs: 200000},
		{Position: 2, Title: "Salt Index", DurationMs: 300000},
	}}}}, nil
}

func (a oneAlbum) Releases(ctx context.Context, priority musicbrainz.Priority, group string) ([]musicbrainz.Release, error) {
	_, release, err := a.Album(ctx, priority, group, "")
	return []musicbrainz.Release{release}, err
}

func (oneAlbum) Search(context.Context, musicbrainz.Priority, string, string, int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return nil, nil
}

func (oneAlbum) SearchRecordings(context.Context, musicbrainz.Priority, string, string, int) ([]musicbrainz.RecordingMatch, error) {
	return nil, nil
}

func (oneAlbum) SearchReleases(context.Context, musicbrainz.Priority, musicbrainz.ReleaseQuery, int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return nil, nil
}

type previewPolicy struct{}

func (previewPolicy) ImportAddUnknown() bool { return true }

func (previewPolicy) ImportAutoCommitConfidence() float64 { return 0.9 }

func (previewPolicy) RefusedByExclusion(string, string, *int64) (string, bool) { return "", false }

// "Use a file I have": the preview names where the copy goes, the job puts exactly that copy on the track as its own
// object, and the file chosen stays as it was.
func TestUseFile_ALibraryFileIsCopiedOntoTheTrack(t *testing.T) {
	env := newUpgradeEnv(t, 192)
	source := path.Join(commitDestRoot, "Old Sampler", "07 Glass Meridian.mp3")
	writeSource := func(file string) {
		t.Helper()
		if err := env.fsys.MkdirAll(path.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		handle, err := env.fsys.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := handle.Write(bytes.Repeat([]byte("meridian"), borrowedBytes/8)); err != nil {
			t.Fatal(err)
		}
		if err := handle.Close(); err != nil {
			t.Fatal(err)
		}
	}
	writeSource(source)
	// The configured order would take the file away.
	env.ladder = []mover.PlaceMethod{mover.PlaceMove}
	physical := library.NewPhysical(env.search.library)
	held, err := physical.RegisterBatch(t.Context(), commitDestRootID, []library.PhysicalFile{
		{RelPath: "Old Sampler/07 Glass Meridian.mp3", SizeBytes: borrowedBytes, QuickHash: quickHashOf(t, env, source), FirstSeenAt: env.search.clock.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}

	importer := music.NewImporter(music.ImporterConfig{Tool: oneFileTool{}, Albums: oneAlbum{}, Committer: env.committer})
	sessions, packs := library.NewImportSessions(env.search.library), library.NewPacks(env.search.library)
	manual := importjob.NewManualCommitter(env.fsys, sessions, packs, func(int64) batch.Importer { return importer })
	named := batch.Named{Provider: music.ProviderReleaseGroup, ExternalID: "rg-meridian"}

	preview, err := manual.PreviewFile(t.Context(), env.item.CategoryID, source, importjob.UseFile{Provider: named.Provider, ExternalID: named.ExternalID, Disc: 1, Track: 1})
	if err != nil {
		t.Fatal(err)
	}
	wantFile := []batch.PairedFile{{RelPath: "07 Glass Meridian.mp3", Title: "Glass Meridian", Codec: "mp3", DurationMs: 200000, Disc: 1, Track: 1}}
	if !reflect.DeepEqual(preview.Pairing.Files, wantFile) || preview.Pairing.ReleaseID != "rel-meridian" {
		t.Fatalf("preview = %+v", preview.Pairing)
	}
	const planned = commitDestRoot + "/Mirela Tovan/Quiet Meridian (2015)/Mirela Tovan - 01 - Glass Meridian.mp3"
	if preview.Planned != planned {
		t.Errorf("planned = %q, want %q", preview.Planned, planned)
	}
	if _, err := env.fsys.Stat(planned); err == nil {
		t.Fatal("the preview placed the file")
	}

	category := env.item.CategoryID
	payload, err := json.Marshal(importjob.Payload{
		SourcePath: source, Origin: library.ImportOriginManual, CategoryID: &category, Preview: true,
		Use: &importjob.UseFile{Provider: named.Provider, ExternalID: named.ExternalID, ReleaseID: "rel-meridian", Disc: 1, Track: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	job := importjob.NewJob(importjob.Config{
		FS: env.fsys, Sessions: sessions, Policy: previewPolicy{}, Packs: packs,
		Importers: map[string]batch.Importer{"music": importer}, MediaTypeOf: func(int64) string { return "music" }, Unassigned: "music",
		PlaceUse: manual.PlaceFile, Clock: env.search.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{ID: 1, Type: importjob.JobType, Payload: payload, MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}

	for _, file := range []string{source, planned} {
		if _, err := env.fsys.Stat(file); err != nil {
			t.Errorf("%s: %v, want both the chosen file and its copy", file, err)
		}
	}
	if info, err := env.fsys.Stat(planned); err != nil || info.Nlink != 1 {
		t.Errorf("copy = %+v, %v; want a file of its own, never a second name of the chosen one", info, err)
	}
	identity := library.NewIdentity(env.search.library)
	work, found, err := identity.KnownWork(t.Context(), music.ProviderReleaseGroup, "rg-meridian")
	if err != nil || !found {
		t.Fatalf("album not created: %v", err)
	}
	roots, err := identity.WorkFileRoots(t.Context(), work.WorkID)
	if err != nil || len(roots) != 1 || roots[0].MediaObjectID == held[0].MediaObjectID {
		t.Fatalf("album holds %+v, %v; want one object of its own, not %d", roots, err, held[0].MediaObjectID)
	}
	paths, err := physical.PathsForObject(t.Context(), held[0].MediaObjectID)
	if err != nil || len(paths) != 1 || paths[0].RelPath != "Old Sampler/07 Glass Meridian.mp3" {
		t.Errorf("the chosen file's paths = %+v, %v", paths, err)
	}
	if !slices.Contains(env.libraryFiles(t), "Old Sampler/07 Glass Meridian.mp3") {
		t.Errorf("library files = %v", env.libraryFiles(t))
	}
}

// A file of the person's own outside every library stays theirs, and one whose track was filled meanwhile is left out.
func TestUseFile_TheChosenFileIsNeverTakenAway(t *testing.T) {
	for name, filled := range map[string]bool{"placed as a copy": false, "track filled meanwhile": true} {
		t.Run(name, func(t *testing.T) {
			env := newUpgradeEnv(t, 192)
			env.ladder = []mover.PlaceMethod{mover.PlaceMove}
			source := path.Join(commitSourceRoot, "mine", "07 Glass Meridian.mp3")
			writeBorrowed(t, env, source)
			sessions, manual, job := useFileJob(t, env, func(context.Context, int64, int64) (bool, error) { return filled, nil })
			runUseFile(t, env, job, source)

			info, err := env.fsys.Stat(source)
			if err != nil || info.Nlink != 1 {
				t.Fatalf("the chosen file = %+v, %v; want it kept, with no second name", info, err)
			}
			_ = manual
			done, err := sessions.ListBySourcePath(t.Context(), source, library.ImportDone)
			if err != nil || len(done) != 1 {
				failed, _ := sessions.ListBySourcePath(t.Context(), source, library.ImportFailed)
				done = failed
			}
			if len(done) != 1 {
				t.Fatalf("sessions = %+v", done)
			}
			units, err := sessions.ListUnits(t.Context(), done[0].ID)
			if err != nil || len(units) != 1 {
				t.Fatalf("units = %+v, %v", units, err)
			}
			want := [2]string{library.UnitCommit, "manual override"}
			if filled {
				want = [2]string{library.UnitSkip, library.UnitReasonTrackFilled}
			}
			if got := [2]string{units[0].Decision, units[0].Reason}; got != want {
				t.Errorf("unit = %v, want %v", got, want)
			}
			placed := slices.Contains(env.libraryFiles(t), "Mirela Tovan/Quiet Meridian (2015)/Mirela Tovan - 01 - Glass Meridian.mp3")
			if placed == filled {
				t.Errorf("library files = %v", env.libraryFiles(t))
			}
		})
	}
}

// Only "Use a file I have" copies: a person's import of a folder below a root still moves where the order says so.
func TestImport_AFolderBelowARootStillMoves(t *testing.T) {
	env := newUpgradeEnv(t, 192)
	env.ladder = []mover.PlaceMethod{mover.PlaceMove}
	source := path.Join(commitDestRoot, "_unsorted", "07 Glass Meridian.mp3")
	writeBorrowed(t, env, source)
	sessions, manual, job := useFileJob(t, env, nil)
	category := env.item.CategoryID
	payload, err := json.Marshal(importjob.Payload{SourcePath: source, Origin: library.ImportOriginManual, CategoryID: &category, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := job.Run(t.Context(), jobs.Job{ID: 1, Type: importjob.JobType, Payload: payload, MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	done, err := sessions.ListBySourcePath(t.Context(), source, library.ImportDone)
	if err != nil || len(done) != 1 {
		t.Fatalf("sessions = %+v, %v", done, err)
	}
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 {
		t.Fatalf("units = %+v, %v", units, err)
	}
	if _, err := manual.CommitHeldPaired(t.Context(), units[0].ID,
		batch.Named{Provider: music.ProviderReleaseGroup, ExternalID: "rg-meridian"}, "rel-meridian",
		[]batch.Pair{{RelPath: "07 Glass Meridian.mp3", Disc: 1, Track: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.fsys.Stat(source); err == nil {
		t.Errorf("library files = %v; the folder's file was copied, not moved", env.libraryFiles(t))
	}
	byUnit, err := sessions.UnitFiles(t.Context(), done[0].ID)
	files := byUnit[units[0].ID]
	if err != nil || len(files) != 1 {
		t.Fatalf("placed files = %+v, %v", files, err)
	}
	named, err := library.NewUnidentified(env.search.library).ManuallyIdentified(t.Context(), []int64{files[0].MediaObjectID})
	if err != nil || !named[files[0].MediaObjectID] {
		t.Errorf("named by hand = %v, %v; a scan would match the file by its own tags again", named, err)
	}
}

func writeBorrowed(t *testing.T, env *upgradeEnv, file string) {
	t.Helper()
	if err := env.fsys.MkdirAll(path.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	handle, err := env.fsys.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Write(bytes.Repeat([]byte("meridian"), borrowedBytes/8)); err != nil {
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
}

func useFileJob(
	t *testing.T, env *upgradeEnv, filled func(context.Context, int64, int64) (bool, error),
) (library.ImportSessions, importjob.ManualCommitter, *importjob.Job) {
	t.Helper()
	importer := music.NewImporter(music.ImporterConfig{Tool: oneFileTool{}, Albums: oneAlbum{}, Committer: env.committer})
	sessions, packs := library.NewImportSessions(env.search.library), library.NewPacks(env.search.library)
	manual := importjob.NewManualCommitter(env.fsys, sessions, packs, func(int64) batch.Importer { return importer })
	return sessions, manual, importjob.NewJob(importjob.Config{
		FS: env.fsys, Sessions: sessions, Policy: previewPolicy{}, Packs: packs,
		Importers: map[string]batch.Importer{"music": importer}, MediaTypeOf: func(int64) string { return "music" }, Unassigned: "music",
		PlaceUse: manual.PlaceFile, PartFilled: filled, Clock: env.search.clock, Logger: slog.New(slog.DiscardHandler),
	})
}

// runUseFile runs "Use a file I have" for the album's first track; a refusal is the job's error.
func runUseFile(t *testing.T, env *upgradeEnv, job *importjob.Job, source string) {
	t.Helper()
	category := env.item.CategoryID
	payload, err := json.Marshal(importjob.Payload{
		SourcePath: source, Origin: library.ImportOriginManual, CategoryID: &category, Preview: true,
		Use: &importjob.UseFile{Provider: music.ProviderReleaseGroup, ExternalID: "rg-meridian", ReleaseID: "rel-meridian", Disc: 1, Track: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = job.Run(t.Context(), jobs.Job{ID: 1, Type: importjob.JobType, Payload: payload, MaxAttempts: 1})
}

func quickHashOf(t *testing.T, env *upgradeEnv, file string) string {
	t.Helper()
	hash, err := library.QuickHash(env.fsys, file, borrowedBytes)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}
