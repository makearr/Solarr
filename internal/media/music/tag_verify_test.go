package music_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// audioFiles is a tagger over files of the form "audio|tags": the hash covers what precedes the bar.
type audioFiles struct {
	mediatool.Tool
	fs fsx.FS
	// flip makes the tagger change the first audio byte as well.
	flip bool
	// hashErr fails the hash of every path ending in the key.
	hashErr map[string]error
	hashed  []string
}

func (f *audioFiles) WriteTags(_ context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	results := make([]mediatool.TagResult, len(edits))
	for i, edit := range edits {
		file, err := f.fs.Open(edit.Path)
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(file)
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		if f.flip {
			content[0] ^= 1
		}
		if err := fsx.WriteAtomic(f.fs, edit.Path, func(w io.Writer) error {
			_, err := w.Write(append(content, "|tags"...))
			return err
		}); err != nil {
			return nil, err
		}
		results[i].Changed = []string{"title"}
	}
	return results, nil
}

func (f *audioFiles) AudioStreamMD5(_ context.Context, path string) (string, error) {
	f.hashed = append(f.hashed, path)
	for suffix, err := range f.hashErr {
		if strings.HasSuffix(path, suffix) {
			return "", err
		}
	}
	file, err := f.fs.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	audio, _, _ := strings.Cut(string(content), "|")
	return audio, nil
}

const verifiedTrack = "/music/Heka/Zanuvode/01.m4a"

var verified = music.TagOptions{WriteIDs: true, VerifyAudio: true}

func newVerifyFixture(t *testing.T, options music.TagOptions) (*tagWritebackFixture, *audioFiles) {
	t.Helper()
	fixture := newTagWritebackJob(t, music.TagRoot{ID: 1, Path: "/music", Options: options})
	identifyFile(t, fixture.opened, "Heka/Zanuvode/01.m4a", "rg-1", "rel-1")
	putFile(t, fixture.fs, verifiedTrack, "audio")
	tool := &audioFiles{fs: fixture.fs}
	fixture.job = fixture.jobWith(tool)
	return fixture, tool
}

type tagRecord struct {
	Written, Error string
	Recorded       bool
}

func recordOf(t *testing.T, fixture *tagWritebackFixture) tagRecord {
	t.Helper()
	var written, failure, digest string
	err := fixture.opened.Read().QueryRowContext(t.Context(), "SELECT COALESCE(written, ''), COALESCE(error, ''), COALESCE(digest, '') FROM tag_writeback").Scan(&written, &failure, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return tagRecord{}
	}
	if err != nil {
		t.Fatal(err)
	}
	return tagRecord{Written: written, Error: failure, Recorded: digest != ""}
}

func runVerify(t *testing.T, fixture *tagWritebackFixture) error {
	t.Helper()
	fixture.clock.Advance(time.Hour) // past the quiet time of a file just written
	return fixture.job.Run(t.Context(), jobs.Job{Type: music.TagWritebackJobType})
}

func noCopyLeft(t *testing.T, fixture *tagWritebackFixture) {
	t.Helper()
	if _, err := fixture.fs.Lstat(verifiedTrack + ".solarr-tag"); err == nil {
		t.Error("the private copy was left behind")
	}
}

func TestTagWriteback_AVerifiedWriteReplacesTheFileAndKeepsItsMode(t *testing.T) {
	fixture, tool := newVerifyFixture(t, verified)
	if err := fixture.fs.Chmod(verifiedTrack, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := runVerify(t, fixture); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := readFile(t, fixture.fs, verifiedTrack); got != "audio|tags" {
		t.Errorf("file = %q, want the tagged copy", got)
	}
	info, err := fixture.fs.Stat(verifiedTrack)
	if err != nil || info.Mode.Perm() != fs.FileMode(0o640) {
		t.Errorf("mode = %v, %v, want 0640", info.Mode, err)
	}
	if want := []string{verifiedTrack, verifiedTrack + ".solarr-tag"}; !slices.Equal(tool.hashed, want) {
		t.Errorf("hashed %v, want %v", tool.hashed, want)
	}
	if got, want := recordOf(t, fixture), (tagRecord{Written: "title", Recorded: true}); got != want {
		t.Errorf("record = %+v, want %+v", got, want)
	}
	noCopyLeft(t, fixture)
}

func TestTagWriteback_AWriteThatChangesTheAudioIsThrownAway(t *testing.T) {
	fixture, tool := newVerifyFixture(t, verified)
	tool.flip = true
	if err := runVerify(t, fixture); err == nil || !strings.Contains(err.Error(), music.TagWriteAudioChanged) {
		t.Fatalf("Run = %v, want the job to name %s", err, music.TagWriteAudioChanged)
	}
	if got := readFile(t, fixture.fs, verifiedTrack); got != "audio" {
		t.Errorf("file = %q, want the original", got)
	}
	if got, want := recordOf(t, fixture), (tagRecord{Error: music.TagWriteAudioChanged, Recorded: true}); got != want {
		t.Errorf("record = %+v, want %+v", got, want)
	}
	noCopyLeft(t, fixture)
	tool.hashed = nil
	if err := runVerify(t, fixture); err != nil || len(tool.hashed) != 0 {
		t.Errorf("second run = %v, hashed %v, want the same write not tried again", err, tool.hashed)
	}
}

func TestTagWriteback_AnOriginalThatCannotBeHashedIsWrittenUnverified(t *testing.T) {
	fixture, tool := newVerifyFixture(t, verified)
	tool.hashErr = map[string]error{".m4a": mediatool.ErrToolMissing}
	if err := runVerify(t, fixture); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := readFile(t, fixture.fs, verifiedTrack); got != "audio|tags" {
		t.Errorf("file = %q, want the tagged copy", got)
	}
}

func TestTagWriteback_ACopyThatCannotBeHashedIsNotTakenAndIsTriedAgain(t *testing.T) {
	fixture, tool := newVerifyFixture(t, verified)
	tool.hashErr = map[string]error{".solarr-tag": errors.New("cannot read")}
	if err := runVerify(t, fixture); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := readFile(t, fixture.fs, verifiedTrack); got != "audio" {
		t.Errorf("file = %q, want the original", got)
	}
	if got := recordOf(t, fixture); got.Recorded || got.Error == "" {
		t.Errorf("record = %+v, want an error and no digest", got)
	}
	noCopyLeft(t, fixture)
}

// Without the check the file is written in place; its audio is read once afterwards, so its history can tell it apart.
func TestTagWriteback_WithoutTheCheckTheFileIsWrittenInPlace(t *testing.T) {
	fixture, tool := newVerifyFixture(t, idsOnly)
	if err := runVerify(t, fixture); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := readFile(t, fixture.fs, verifiedTrack); got != "audio|tags" || !reflect.DeepEqual(tool.hashed, []string{verifiedTrack}) {
		t.Errorf("file = %q, hashed %v, want it written in place and hashed once", got, tool.hashed)
	}
}
