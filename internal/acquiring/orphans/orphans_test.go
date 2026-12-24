package orphans_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/orphans"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

type fakeClient struct {
	download.Client
	items []download.Download
	err   error
}

func (f fakeClient) Downloads(context.Context, string) ([]download.Download, error) {
	return f.items, f.err
}

type fakeHolder struct {
	fakeClient
	folders map[string]string
}

func (f fakeHolder) Holdings(context.Context) (download.Holdings, error) {
	return download.Holdings{Downloads: f.items, CategoryFolders: f.folders, DefaultFolder: "/client/done"}, f.err
}

type env struct {
	fsys       *fsx.Mem
	clock      *clock.Fake
	clients    []orphans.Client
	roots      []string
	manual     []string
	references orphans.References
	ignored    []string
	recycled   []string
}

const own = "/local/done/own"

// newEnv is one mapped client whose category holds a claimed, an unclaimed and a pending download.
func newEnv(t *testing.T) *env {
	t.Helper()
	fake := clock.NewFake(time.Date(2030, 1, 10, 0, 0, 0, 0, time.UTC))
	e := &env{fsys: fsx.NewMem(fake), clock: fake, references: orphans.References{Pending: []string{own + "/Waiting"}}}
	for _, file := range []string{"Held/01.flac", "Left Over/01.flac", "Left Over/CD2/02.flac", "Waiting/01.flac", "single.flac", "_UNPACK_x/a", ".hidden/a", "recycle-bin/a"} {
		e.write(t, own+"/"+file)
	}
	e.client("first", fakeHolder{
		fakeClient: fakeClient{items: []download.Download{{Name: "Held", Path: "/client/done/own/Held"}}},
		folders:    map[string]string{"solarr-music": "/client/done/own", "tv": "/client/done/tv"},
	})
	fake.Advance(72 * time.Hour)
	return e
}

func (e *env) write(t *testing.T, file string) {
	t.Helper()
	if err := e.fsys.MkdirAll(path.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := e.fsys.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "abc"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func (e *env) client(name string, source download.Client) {
	e.clients = append(e.clients, orphans.Client{
		Name: name, Source: source, MappedRoot: "/local/done", Categories: []string{"solarr-music"},
		Local: func(reported string) string { return strings.Replace(reported, "/client/done", "/local/done", 1) },
	})
}

func (e *env) finder() orphans.Finder {
	return orphans.Finder{Config: orphans.Config{
		Clients:         func(context.Context) ([]orphans.Client, error) { return e.clients, nil },
		LibraryRoots:    func(context.Context) ([]string, error) { return e.roots, nil },
		DownloadFolders: func(context.Context) ([]string, error) { return e.manual, nil },
		References:      func(context.Context) (orphans.References, error) { return e.references, nil },
		Pending:         func(context.Context) ([]string, error) { return e.references.Pending, nil },
		Ignored:         func() []string { return e.ignored },
		Recycle: func(_ context.Context, root, file string) error {
			e.recycled = append(e.recycled, root+" "+file)
			return e.fsys.Remove(file)
		},
		FS: e.fsys, Clock: e.clock,
	}}
}

func (e *env) found(t *testing.T) (orphans.Report, []string) {
	t.Helper()
	report, err := e.finder().Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, entry := range report.Entries {
		paths = append(paths, strings.TrimPrefix(entry.Path, own+"/"))
	}
	slices.Sort(paths)
	return report, paths
}

func TestFinder_FindsOnlyWhatNothingClaims(t *testing.T) {
	e := newEnv(t)
	report, paths := e.found(t)
	if !slices.Equal(paths, []string{"Left Over", "single.flac"}) || report.Blocked != "" || len(report.Skipped) != 0 {
		t.Fatalf("found %v, %+v", paths, report)
	}
	if report.Entries[0].Bytes != 6 || report.Entries[0].Category != "solarr-music" || report.Entries[0].Client != "first" {
		t.Errorf("entry %+v", report.Entries[0])
	}
	if len(e.recycled) != 0 {
		t.Errorf("a scan recycled %v", e.recycled)
	}
}

func TestFinder_RunRecyclesThemAboveTheCategoryFolder(t *testing.T) {
	e := newEnv(t)
	_, removed, err := e.finder().Run(t.Context())
	if err != nil || removed != 2 {
		t.Fatalf("removed %d, %v", removed, err)
	}
	slices.Sort(e.recycled)
	want := []string{
		"/local/done " + own + "/Left Over/01.flac", "/local/done " + own + "/Left Over/CD2/02.flac", "/local/done " + own + "/single.flac",
	}
	if !slices.Equal(e.recycled, want) {
		t.Errorf("recycled %v", e.recycled)
	}
	if _, err := e.fsys.Lstat(own + "/Left Over"); err == nil {
		t.Error("the emptied folder stayed")
	}
}

// A client that does not answer claims nothing, so nothing at all may be called unclaimed.
func TestFinder_DoesNothingUnlessEveryClientAnswers(t *testing.T) {
	down := errors.New("down")
	for name, source := range map[string]download.Client{
		"a lister": fakeClient{err: down}, "a holder": fakeHolder{fakeClient: fakeClient{err: down}}, "one that cannot be built": nil,
	} {
		e := newEnv(t)
		e.client("second", source)
		report, removed, err := e.finder().Run(t.Context())
		if err != nil || removed != 0 || len(e.recycled) != 0 || len(report.Entries) != 0 ||
			report.Blocked != orphans.BlockedClient || report.BlockedClient != "second" {
			t.Errorf("%s: %+v %d %v %v", name, report, removed, err, e.recycled)
		}
	}
}

func TestFinder_DoesNothingWhileAPathMappingIsUnavailable(t *testing.T) {
	e := newEnv(t)
	e.client("second", fakeClient{})
	e.clients[1].MappedRoot = "/local/unmounted"
	report, removed, err := e.finder().Run(t.Context())
	if err != nil || removed != 0 || len(e.recycled) != 0 || report.Blocked != orphans.BlockedMapping || report.BlockedClient != "second" {
		t.Errorf("%+v %d %v %v", report, removed, err, e.recycled)
	}
}

// Whatever any client, any category, claims stays, by path or by name.
func TestFinder_AnotherClientsItemsClaimToo(t *testing.T) {
	for name, item := range map[string]download.Download{
		"by path":          {Path: "/client/done/own/Left Over/CD2", Category: "tv"},
		"by name":          {Name: "Left.Over"},
		"the whole folder": {Path: "/client/done/own"},
	} {
		e := newEnv(t)
		e.client("second", fakeClient{items: []download.Download{item}})
		_, paths := e.found(t)
		if slices.Contains(paths, "Left Over") {
			t.Errorf("%s: %v", name, paths)
		}
	}
}

func TestFinder_LeavesWhatIsIgnoredOrStillChanging(t *testing.T) {
	for _, term := range []string{"left", "SOLARR-MUSIC", "cafe01"} {
		e := newEnv(t)
		e.references.Hashes = map[string]string{own + "/Left Over": "CAFE01"}
		e.ignored = []string{" ", term}
		if _, paths := e.found(t); slices.Contains(paths, "Left Over") {
			t.Errorf("%s ignored: %v", term, paths)
		}
	}
	e := newEnv(t)
	e.write(t, own+"/Left Over/CD2/new.flac")
	if _, paths := e.found(t); !slices.Equal(paths, []string{"single.flac"}) {
		t.Errorf("a file written just now: %v", paths)
	}
	e = newEnv(t)
	if err := e.fsys.Symlink("/library", own+"/Left Over/link"); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(72 * time.Hour)
	if _, paths := e.found(t); !slices.Equal(paths, []string{"single.flac"}) {
		t.Errorf("a link inside: %v", paths)
	}
}

func TestFinder_LeavesACategoryThatIsNotSolarrsAlone(t *testing.T) {
	for reason, change := range map[orphans.SkipReason]func(*env){
		orphans.SkipSharedName: func(e *env) { e.clients[0].Categories = []string{"tv"} },
		orphans.SkipNoFolder:   func(e *env) { e.clients[0].Categories = []string{"solarr-book"} },
		orphans.SkipLibrary:    func(e *env) { e.roots = []string{own + "/Held"} },
		orphans.SkipManualFolder: func(e *env) {
			e.manual = []string{"/local/done/own"}
		},
		orphans.SkipSharedFolder: func(e *env) {
			e.client("second", fakeHolder{folders: map[string]string{"films": "/client/done/own/films"}})
			e.clients[1].Categories = nil
		},
		orphans.SkipDefaultFolder: func(e *env) {
			e.clients[0].Source = fakeHolder{folders: map[string]string{"solarr-music": "/client/done"}}
		},
		orphans.SkipUnmapped: func(e *env) {
			e.clients[0].Source = fakeHolder{folders: map[string]string{"solarr-music": "/other/own"}}
		},
		orphans.SkipUnsupported: func(e *env) { e.clients[0].Source = fakeClient{} },
		orphans.SkipMissing: func(e *env) {
			e.clients[0].Source = fakeHolder{folders: map[string]string{"solarr-music": "/client/done/gone"}}
		},
	} {
		e := newEnv(t)
		change(e)
		report, paths := e.found(t)
		if len(paths) != 0 || len(report.Skipped) == 0 || report.Skipped[0].Reason != reason {
			t.Errorf("%s: found %v, skipped %+v", reason, paths, report.Skipped)
		}
	}
}

// A new or reset client answers and lists nothing, which would make everything look unclaimed.
func TestFinder_DoesNothingWhileAnOwningClientListsNothing(t *testing.T) {
	e := newEnv(t)
	e.clients[0].Source = fakeHolder{folders: map[string]string{"solarr-music": "/client/done/own"}}
	report, removed, err := e.finder().Run(t.Context())
	if err != nil || removed != 0 || len(e.recycled) != 0 || len(report.Entries) != 0 ||
		report.Blocked != orphans.BlockedEmpty || report.BlockedClient != "first" {
		t.Errorf("%+v %d %v %v", report, removed, err, e.recycled)
	}

	// Two clients on one folder: the silent one blocks though the other lists something.
	e = newEnv(t)
	e.client("second", fakeHolder{folders: map[string]string{"solarr-music": "/client/done/own"}})
	if report, _ := e.found(t); report.Blocked != orphans.BlockedEmpty || report.BlockedClient != "second" {
		t.Errorf("a shared folder: %+v", report)
	}

	// An empty folder has nothing to lose.
	e = newEnv(t)
	e.clients[0].Source = fakeHolder{folders: map[string]string{"solarr-music": "/client/done/bare"}}
	if err := e.fsys.MkdirAll("/local/done/bare/_UNPACK_y", 0o755); err != nil {
		t.Fatal(err)
	}
	if report, _ := e.found(t); report.Blocked != "" || report.Checked != 1 {
		t.Errorf("an empty folder: %+v", report)
	}
}

// removing runs change once, right after the first file has gone.
func (e *env) removing(change func()) orphans.Finder {
	finder := e.finder()
	recycle := finder.Config.Recycle
	finder.Config.Recycle = func(ctx context.Context, root, file string) error {
		err := recycle(ctx, root, file)
		if len(e.recycled) == 1 {
			change()
		}
		return err
	}
	return finder
}

func TestFinder_LooksAtEveryEntryAgainBeforeItGoes(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *env){
		"an import now waits on it": func(_ *testing.T, e *env) { e.references.Pending = append(e.references.Pending, own+"/single.flac") },
		"it was written again":      func(t *testing.T, e *env) { e.write(t, own+"/single.flac") },
		"it is ignored now":         func(_ *testing.T, e *env) { e.ignored = []string{"single"} },
		"it is gone":                func(_ *testing.T, e *env) { _ = e.fsys.Remove(own + "/single.flac") },
	} {
		e := newEnv(t)
		e.write(t, own+"/zz.flac")
		e.clock.Advance(72 * time.Hour)
		_, removed, err := e.removing(func() { change(t, e) }).Run(t.Context())
		if err != nil || removed != 2 || slices.ContainsFunc(e.recycled, func(each string) bool { return strings.HasSuffix(each, "single.flac") }) {
			t.Errorf("%s: removed %d, %v, recycled %v", name, removed, err, e.recycled)
		}
	}
}

func TestFinder_AsksTheClientsAgainForEveryChunk(t *testing.T) {
	held := []download.Download{{Name: "Held", Path: "/client/done/own/Held"}}
	folders := map[string]string{"solarr-music": "/client/done/own"}
	for name, tc := range map[string]struct {
		later   fakeHolder
		blocked orphans.Blocked
		removed int
	}{
		"unchanged":     {fakeHolder{fakeClient{items: held}, folders}, "", 62},
		"gone silent":   {fakeHolder{fakeClient{}, folders}, orphans.BlockedEmpty, 50},
		"not answering": {fakeHolder{fakeClient{err: errors.New("down")}, folders}, orphans.BlockedClient, 50},
		"claims the rest": {fakeHolder{fakeClient{items: append([]download.Download{{Path: "/client/done/own"}}, held...)}, folders},
			"", 50},
	} {
		e := newEnv(t)
		for i := range 60 {
			e.write(t, fmt.Sprintf("%s/track %02d.flac", own, i))
		}
		e.clock.Advance(72 * time.Hour)
		report, removed, err := e.removing(func() { e.clients[0].Source = tc.later }).Run(t.Context())
		if err != nil || removed != tc.removed || report.Blocked != tc.blocked {
			t.Errorf("%s: removed %d, blocked %q, %v", name, removed, report.Blocked, err)
		}
	}
}
