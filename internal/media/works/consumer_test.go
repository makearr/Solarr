package works_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/migrations"
)

const scanRoot = "/library"

// answers is a matcher that says of each file, by path, what a test wants; units are folders.
type answers map[string]batch.FileMatch

func (a answers) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	for index, unit := range request.Units {
		matches[index].Files = map[string]batch.FileMatch{}
		for _, file := range unit.Media {
			matches[index].Files[file.RelPath] = a[file.RelPath]
		}
	}
	return matches
}

type categoryMap map[int64]settings.Category

func (c categoryMap) Category(id int64) (settings.Category, bool) {
	category, found := c[id]
	return category, found
}

// scanFixture is a migrated library and a filesystem holding the root.
type scanFixture struct {
	opened *store.Store
	fsys   *fsx.Mem
	clock  *clock.Fake
	// recorded is every round the hook saw.
	recorded []works.Recorded
}

func newScanFixture(t *testing.T) *scanFixture {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatal(err)
	}
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll(scanRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	return &scanFixture{opened: opened, fsys: fsys, clock: fake}
}

// consumer is a link-only consumer over the fixture with matcher; adjust changes its config before it is built.
func (f *scanFixture) consumer(matcher batch.Matcher, adjust func(*works.ConsumerConfig)) works.Consumer {
	identity := library.NewIdentity(f.opened)
	attempts := library.NewAttempts(f.opened)
	desired := library.NewDesired(f.opened)
	config := works.ConsumerConfig{
		MediaType: "music", Plural: "albums", UnitOf: func(_ int64, relPath string) string { return path.Dir(relPath) },
		Matcher: matcher, FS: f.fsys, Physical: library.NewPhysical(f.opened), Unidentified: library.NewUnidentified(f.opened),
		Series: library.NewSeries(f.opened), Clock: f.clock, Logger: slog.New(slog.DiscardHandler),
		Identity: &identity, Attempts: &attempts, Desired: &desired,
		AfterRecord: func(ctx context.Context, recorded works.Recorded) error {
			f.recorded = append(f.recorded, recorded)
			// The type wants every work it records, as music's discovery does.
			for _, file := range recorded.Files {
				if file.WorkID > 0 {
					if _, err := desired.EnsureAlbumItem(ctx, library.AlbumRequest{WorkID: file.WorkID, CategoryID: 1, ProfileID: 1, Monitored: true}); err != nil {
						return err
					}
				}
			}
			return nil
		},
	}
	if adjust != nil {
		adjust(&config)
	}
	return works.NewConsumer(config)
}

// files writes the files and answers them as a sweep observes them.
func (f *scanFixture) files(t *testing.T, relPaths ...string) []scan.Observed {
	t.Helper()
	observed := make([]scan.Observed, len(relPaths))
	for i, relPath := range relPaths {
		absolute := path.Join(scanRoot, relPath)
		if err := f.fsys.MkdirAll(path.Dir(absolute), 0o755); err != nil {
			t.Fatal(err)
		}
		content := []byte("bytes of " + relPath)
		file, err := f.fsys.Create(absolute)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(content); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		observed[i] = scan.Observed{
			File:  scan.Found{RelPath: relPath, SizeBytes: int64(len(content)), ModTime: time.Unix(1_700_000_000, 0).UTC()},
			Probe: mediatool.Probe{Path: absolute, Tags: mediatool.Tags{"date": "1999-05-04"}},
		}
	}
	return observed
}

var scanRootFolder = settings.RootFolder{ID: 1, Path: scanRoot, Online: true, Writable: true}

func (f *scanFixture) observe(t *testing.T, consumer works.Consumer, observed []scan.Observed) {
	t.Helper()
	if err := consumer.Observe(t.Context(), scanRootFolder, 1, observed); err != nil {
		t.Fatalf("Observe: %v", err)
	}
}

// rows answers a query's rows as text, one line per row.
func (f *scanFixture) rows(t *testing.T, query string, args ...any) []string {
	t.Helper()
	rows, err := f.opened.Read().QueryContext(t.Context(), query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		line := ""
		for i, value := range values {
			if i > 0 {
				line += " "
			}
			line += value.String
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// linked is each file's path and the external id of the work it is linked to.
func (f *scanFixture) linked(t *testing.T) []string {
	return f.rows(t, `SELECT lp.rel_path, x.provider || '=' || x.external_id FROM library_path lp
		JOIN work_file wf ON wf.media_object_id = lp.media_object_id JOIN work_external_id x ON x.work_id = wf.work_id ORDER BY 1, 2`)
}

func verified(id, title string) *batch.FileWork {
	return &batch.FileWork{
		External: model.ExternalID{Provider: "test:album", ExternalID: id, Confidence: 0.95},
		Work:     library.WorkIdentity{MediaType: "music", CanonicalTitle: title, SortTitle: library.SortTitle(title)},
	}
}

func unverified(folder string) *batch.FileWork {
	return &batch.FileWork{
		External: model.ExternalID{Provider: "local:folder", ExternalID: folder, Confidence: 0.3},
		Work:     library.WorkIdentity{MediaType: "music", CanonicalTitle: path.Base(folder), SortTitle: library.SortTitle(path.Base(folder))},
	}
}

var candidate = []model.Identification{{Strategy: "parse", ExternalID: &model.ExternalID{Provider: "test:album", ExternalID: "maybe"}, Confidence: 0.4}}

func TestObserve_EnsuresEachFilesWorkAndARescanFindsTheSame(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "Mixed/01.flac", "Mixed/02.flac", "Mixed/03.flac")
	consumer := f.consumer(answers{
		"Mixed/01.flac": {Work: verified("a", "Alder Hush")},
		"Mixed/02.flac": {Work: verified("b", "Birch Lull")},
		"Mixed/03.flac": {Work: verified("a", "Alder Hush")},
	}, nil)
	f.observe(t, consumer, observed)
	want := []string{"Mixed/01.flac test:album=a", "Mixed/02.flac test:album=b", "Mixed/03.flac test:album=a"}
	if got := f.linked(t); !slices.Equal(got, want) {
		t.Fatalf("linked %q, want %q", got, want)
	}
	if got := f.rows(t, `SELECT COUNT(*) FROM work`); !slices.Equal(got, []string{"2"}) {
		t.Errorf("works %v, want 2", got)
	}
	if got := createdOf(f.recorded[0]); !slices.Equal(got, []bool{true, true, false}) {
		t.Errorf("created %v, want each work created once", got)
	}
	if len(f.recorded[0].Resolved) != 3 {
		t.Errorf("resolved %v, want every file", f.recorded[0].Resolved)
	}
	if got := f.rows(t, `SELECT monitored FROM desired_item`); !slices.Equal(got, []string{"1", "1"}) {
		t.Errorf("monitored %v, want both identified works wanted", got)
	}

	f.observe(t, consumer, observed)
	if got := f.linked(t); !slices.Equal(got, want) {
		t.Errorf("after the rescan linked %q, want %q", got, want)
	}
	if got := f.rows(t, `SELECT COUNT(*) FROM work`); !slices.Equal(got, []string{"2"}) {
		t.Errorf("after the rescan works %v, want 2", got)
	}
	if got := createdOf(f.recorded[1]); !slices.Equal(got, []bool{false, false, false}) {
		t.Errorf("after the rescan created %v, want none", got)
	}
}

func createdOf(recorded works.Recorded) []bool {
	created := make([]bool, len(recorded.Files))
	for i, file := range recorded.Files {
		created[i] = file.Created
	}
	return created
}

func TestObserve_AnUnverifiedWorkIsLinkedQueuedUnwantedAndLetGoOnceIdentified(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "Odd/01.flac", "Odd/02.flac")
	f.observe(t, f.consumer(answers{
		"Odd/01.flac": {Work: unverified("odd"), Unplaced: true, Candidates: candidate},
		"Odd/02.flac": {Work: unverified("odd"), Unplaced: true},
	}, nil), observed)
	if got, want := f.linked(t), []string{"Odd/01.flac local:folder=odd", "Odd/02.flac local:folder=odd"}; !slices.Equal(got, want) {
		t.Fatalf("linked %q, want %q", got, want)
	}
	if got, want := f.rows(t, `SELECT rel_path, candidates_json != '[]' FROM identification_queue ORDER BY 1`), []string{"Odd/01.flac 1", "Odd/02.flac 0"}; !slices.Equal(got, want) {
		t.Errorf("queue %q, want %q", got, want)
	}
	if got := f.rows(t, `SELECT monitored FROM desired_item`); !slices.Equal(got, []string{"0"}) {
		t.Errorf("monitored %v, want the unverified work unwanted", got)
	}
	if !f.recorded[0].Files[0].Unverified || !f.recorded[0].Files[0].Created || len(f.recorded[0].Resolved) != 0 {
		t.Errorf("recorded %+v, want an unverified work created and nothing resolved", f.recorded[0])
	}

	// A later scan identifies one file: it leaves the local work, which keeps the other.
	f.observe(t, f.consumer(answers{
		"Odd/01.flac": {Work: verified("c", "Cedar Rest")},
		"Odd/02.flac": {Work: unverified("odd"), Unplaced: true},
	}, nil), observed)
	if got, want := f.linked(t), []string{"Odd/01.flac test:album=c", "Odd/02.flac local:folder=odd"}; !slices.Equal(got, want) {
		t.Fatalf("linked %q, want %q", got, want)
	}
	if got := f.rows(t, `SELECT rel_path FROM identification_queue`); !slices.Equal(got, []string{"Odd/02.flac"}) {
		t.Errorf("queue %q, want only the file still unverified", got)
	}
	// The last one too: the local work goes.
	f.observe(t, f.consumer(answers{
		"Odd/01.flac": {Work: verified("c", "Cedar Rest")},
		"Odd/02.flac": {Work: verified("c", "Cedar Rest")},
	}, nil), observed)
	if got := f.rows(t, `SELECT COUNT(*) FROM work_external_id WHERE provider LIKE 'local:%'`); !slices.Equal(got, []string{"0"}) {
		t.Errorf("local works %v, want the unverified work gone", got)
	}
	if got := f.rows(t, `SELECT COUNT(*) FROM identification_queue`); !slices.Equal(got, []string{"0"}) {
		t.Errorf("queue %v, want empty", got)
	}
}

func TestObserve_AnOutageIsNoAnswer(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "Down/01.flac", "Down/02.flac", "Down/03.flac")
	passes := []library.AttemptPass{{Pass: "search", Outcome: "failed"}}
	consumer := f.consumer(answers{
		"Down/01.flac": {Unplaced: true, Retry: true, Candidates: candidate, Passes: passes},
		"Down/02.flac": {Retry: true, Passes: passes},
		"Down/03.flac": {Unplaced: true, Candidates: candidate, Passes: passes},
	}, nil)
	for range 2 {
		f.observe(t, consumer, observed)
	}
	// Seen twice with the same answer: a real answer counts a try, an outage none.
	if got, want := f.rows(t, `SELECT rel_path, tries, next_try_at FROM identification_queue ORDER BY 1`), []string{"Down/01.flac 0 0", "Down/03.flac 1 1577923200"}; !slices.Equal(got, want) {
		t.Errorf("queue %q, want %q", got, want)
	}
	if got, want := f.rows(t, `SELECT lp.rel_path, a.outcome FROM identification_attempt a JOIN library_path lp ON lp.media_object_id = a.media_object_id
		GROUP BY lp.rel_path ORDER BY 1`), []string{"Down/01.flac retry", "Down/02.flac retry", "Down/03.flac queued"}; !slices.Equal(got, want) {
		t.Errorf("attempts %q, want %q", got, want)
	}
	if got := f.linked(t); len(got) != 0 {
		t.Errorf("linked %q, want nothing", got)
	}
}

// oneSourceSilent answers as its matcher does while one of the sources asked has no requests left.
type oneSourceSilent struct {
	answers
	until time.Time
}

func (o oneSourceSilent) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	for _, unit := range request.Units {
		httpx.Tell(batch.Listening(ctx, unit), httpx.Silence{Source: "test", Until: o.until})
	}
	return o.answers.MatchUnits(ctx, request)
}

func TestObserve_ASilentSourceHoldsOnlyFilesNoOtherPlaced(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "Kept/01.flac", "Open/01.flac")
	passes := []library.AttemptPass{{Pass: "search", Outcome: "identified"}}
	f.observe(t, f.consumer(oneSourceSilent{until: time.Unix(1577930000, 0), answers: answers{
		"Kept/01.flac": {Work: verified("d", "Dune Quiet"), Passes: passes},
		"Open/01.flac": {Unplaced: true, Candidates: candidate, Passes: passes},
	}}, nil), observed)
	if got, want := f.rows(t, `SELECT rel_path, tries, next_try_at FROM identification_queue`), []string{"Open/01.flac 0 1577930000"}; !slices.Equal(got, want) {
		t.Errorf("queue %q, want %q", got, want)
	}
	if got, want := f.rows(t, `SELECT lp.rel_path, a.outcome FROM identification_attempt a JOIN library_path lp ON lp.media_object_id = a.media_object_id ORDER BY 1`),
		[]string{"Kept/01.flac identified", "Open/01.flac retry"}; !slices.Equal(got, want) {
		t.Errorf("attempts %q, want %q", got, want)
	}
}

func TestObserve_AttemptsAreKeptOnlyForFilesThatWentThroughPasses(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "Kept/01.flac", "Kept/02.flac")
	f.observe(t, f.consumer(answers{
		"Kept/01.flac": {Work: verified("d", "Dune Quiet"), Passes: []library.AttemptPass{{Pass: "search", Outcome: "identified"}}},
		"Kept/02.flac": {Work: verified("d", "Dune Quiet")},
	}, nil), observed)
	if got, want := f.rows(t, `SELECT lp.rel_path, a.outcome FROM identification_attempt a JOIN library_path lp ON lp.media_object_id = a.media_object_id`), []string{"Kept/01.flac identified"}; !slices.Equal(got, want) {
		t.Errorf("attempts %q, want %q", got, want)
	}
}

func TestObserve_RecordEveryRecordsUnitByUnit(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "A/01.flac", "B/01.flac", "A/02.flac", "C/01.flac")
	consumer := f.consumer(answers{
		"A/01.flac": {Work: verified("a", "A")}, "A/02.flac": {Work: verified("a", "A")},
		"B/01.flac": {Work: verified("b", "B")}, "C/01.flac": {Work: verified("c", "C")},
	}, func(config *works.ConsumerConfig) { config.RecordEvery = 2 })
	f.observe(t, consumer, observed)
	var rounds []int
	for _, recorded := range f.recorded {
		rounds = append(rounds, len(recorded.Files))
	}
	if !slices.Equal(rounds, []int{3, 1}) {
		t.Errorf("round sizes %v, want units A and B together, then C", rounds)
	}
}

func TestEnsure_ChunksCreateEachWorkOnce(t *testing.T) {
	for _, count := range []int{199, 200, 201, 401} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f := newScanFixture(t)
			var relPaths []string
			for i := range count {
				relPaths = append(relPaths, fmt.Sprintf("Many/%03d.flac", i))
			}
			observed := f.files(t, relPaths...)
			registered, err := library.NewPhysical(f.opened).RegisterBatch(t.Context(), 1, physicalFiles(observed))
			if err != nil {
				t.Fatal(err)
			}
			files := make([]works.EnsureFile, count)
			for i, file := range registered {
				// Every file its own work but the last, which shares the first's across the chunks.
				id := fmt.Sprint(i)
				if i == count-1 {
					id = "0"
				}
				files[i] = works.EnsureFile{MediaObjectID: file.MediaObjectID, RootFolderID: 1, Work: *verified(id, "Work "+id)}
			}
			ensure := works.Ensure{Identity: library.NewIdentity(f.opened), Clock: f.clock}
			resolutions, err := ensure.Files(t.Context(), files)
			if err != nil {
				t.Fatal(err)
			}
			if len(resolutions) != count {
				t.Fatalf("%d resolutions, want %d", len(resolutions), count)
			}
			created := 0
			for _, resolution := range resolutions {
				if resolution.WorkCreated {
					created++
				}
			}
			if created != count-1 || resolutions[count-1].WorkID != resolutions[0].WorkID || resolutions[count-1].WorkCreated {
				t.Errorf("created %d (want %d), last %+v first %+v", created, count-1, resolutions[count-1], resolutions[0])
			}
			if got := f.rows(t, `SELECT COUNT(*) FROM work_file`); !slices.Equal(got, []string{fmt.Sprint(count)}) {
				t.Errorf("work files %v, want %d", got, count)
			}
		})
	}
}

func physicalFiles(observed []scan.Observed) []library.PhysicalFile {
	files := make([]library.PhysicalFile, len(observed))
	for i, one := range observed {
		files[i] = library.PhysicalFile{RelPath: one.File.RelPath, SizeBytes: one.File.SizeBytes, QuickHash: fmt.Sprint("hash-", i)}
	}
	return files
}

func TestObserve_ClaimsAFolderOnceAndDatesFilesWhereTheLibraryAsks(t *testing.T) {
	fileManagement := settings.DefaultFileManagement
	fileManagement.ChangeFileDate = settings.FileDateReleaseDate
	for _, tc := range []struct {
		name     string
		root     settings.RootFolder
		category settings.Category
		dated    bool
	}{
		{"asked", scanRootFolder, settings.Category{ID: 1, FileManagement: fileManagement}, true},
		{"not asked", scanRootFolder, settings.Category{ID: 1, FileManagement: settings.DefaultFileManagement}, false},
		{"read-only root", settings.RootFolder{ID: 1, Path: scanRoot, Online: true, Writable: true, ReadOnly: true}, settings.Category{ID: 1, FileManagement: fileManagement}, false},
		{"root not writable", settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, settings.Category{ID: 1, FileManagement: fileManagement}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScanFixture(t)
			observed := f.files(t, "Rel [FLAC]/01.flac", "Rel [FLAC]/02.flac", "Plain/01.flac")
			var asked []string
			consumer := f.consumer(answers{}, func(config *works.ConsumerConfig) {
				config.Categories = categoryMap{1: tc.category}
				config.Claim = func(folder string) (library.AttributeClaim, bool) {
					asked = append(asked, folder)
					return library.AttributeClaim{AudioCodec: "FLAC", Lossless: true}, folder != "Plain"
				}
				config.FileDate = func(observed scan.Observed) (time.Time, bool) {
					date, err := time.Parse(time.DateOnly, observed.Probe.Tags.First("date"))
					return date, err == nil
				}
			})
			if err := consumer.Observe(t.Context(), tc.root, 1, observed); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(asked, []string{"Rel [FLAC]", "Plain"}) {
				t.Errorf("asked %q, want each folder once", asked)
			}
			if got, want := f.rows(t, `SELECT lp.rel_path, a.audio_codec FROM media_object m JOIN library_path lp ON lp.media_object_id = m.id
				JOIN media_attributes a ON a.id = m.claimed_attributes_id ORDER BY 1`), []string{"Rel [FLAC]/01.flac FLAC", "Rel [FLAC]/02.flac FLAC"}; !slices.Equal(got, want) {
				t.Errorf("claimed %q, want %q", got, want)
			}
			info, err := f.fsys.Stat(path.Join(scanRoot, "Plain/01.flac"))
			if err != nil {
				t.Fatal(err)
			}
			if dated := info.ModTime.Equal(time.Date(1999, 5, 4, 0, 0, 0, 0, time.UTC)); dated != tc.dated {
				t.Errorf("dated %v (%v), want %v", dated, info.ModTime, tc.dated)
			}
		})
	}
}

func TestObserve_WithoutIdentityAMatchNamingANewWorkWaitsInReview(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "New/01.flac")
	f.observe(t, f.consumer(answers{"New/01.flac": {Work: verified("e", "Elm"), Candidates: candidate}},
		func(config *works.ConsumerConfig) { config.Identity = nil }), observed)
	if got := f.linked(t); len(got) != 0 {
		t.Errorf("linked %q, want nothing", got)
	}
	if got := f.rows(t, `SELECT rel_path FROM identification_queue`); !slices.Equal(got, []string{"New/01.flac"}) {
		t.Errorf("queue %q, want the file", got)
	}
}

// workFor answers every unit with one work of the library, as movies' match does.
type workFor int64

func (w workFor) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	for index := range matches {
		matches[index] = batch.UnitMatchOf(int64(w), nil)
	}
	return matches
}

func TestObserve_AFileOfAWorkTheLibraryHoldsIsAttachedAndLeavesReview(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "Held/01.flac")
	f.observe(t, f.consumer(answers{"Held/01.flac": {Unplaced: true, Candidates: candidate}}, nil), observed)
	workIDs, err := library.NewIdentity(f.opened).ResolveWorks(t.Context(), f.clock.Now(), []library.WorkLink{{
		Provider: "test:album", ExternalID: "held", Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Held", SortTitle: "held"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewDesired(f.opened).EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: workIDs[0], CategoryID: 1, ProfileID: 1, Monitored: true, RequiredWithoutParts: 1,
	}); err != nil {
		t.Fatal(err)
	}
	f.observe(t, f.consumer(workFor(workIDs[0]), nil), observed)
	if got := f.rows(t, `SELECT COUNT(*) FROM identification_queue`); !slices.Equal(got, []string{"0"}) {
		t.Errorf("queue %v, want the file out of Review", got)
	}
	if got := f.rows(t, `SELECT COUNT(*) FROM desired_item_file`); !slices.Equal(got, []string{"1"}) {
		t.Errorf("attached %v, want the file on its work's item", got)
	}
}

// resolvedUnit answers every unit as resolved to a provider id the library holds no work of, files as files says.
type resolvedUnit struct {
	external model.ExternalID
	files    answers
}

func (r resolvedUnit) MatchUnits(ctx context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := r.files.MatchUnits(ctx, request)
	for index := range matches {
		matches[index].External, matches[index].Title, matches[index].Confidence = &r.external, "Fen Tide", 0.97
	}
	return matches
}

func TestObserve_AUnitResolvedToANewWorkEnsuresItButNotForAFileASourceFailedOn(t *testing.T) {
	f := newScanFixture(t)
	observed := f.files(t, "Fen/01.flac", "Fen/02.flac")
	f.observe(t, f.consumer(resolvedUnit{
		external: model.ExternalID{Provider: "test:album", ExternalID: "fen", Confidence: 0.97},
		files:    answers{"Fen/02.flac": {Retry: true}},
	}, nil), observed)
	if got := f.linked(t); !slices.Equal(got, []string{"Fen/01.flac test:album=fen"}) {
		t.Errorf("linked %q, want only the file the unit answered", got)
	}
	if got := f.rows(t, `SELECT canonical_title FROM work`); !slices.Equal(got, []string{"Fen Tide"}) {
		t.Errorf("works %q, want one named as the match", got)
	}
	if got := f.rows(t, `SELECT COUNT(*) FROM identification_queue`); !slices.Equal(got, []string{"0"}) {
		t.Errorf("queue %v, want nothing waiting", got)
	}
}

// namesWork is a matcher that names every unit's work by provider id, as a type does that adds works itself.
type namesWork struct{ external model.ExternalID }

func (n namesWork) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	for index := range matches {
		matches[index] = batch.UnitMatchOfResolved(0, &n.external, nil)
	}
	return matches
}

// addsInSeries is a type's ENSURE: it stores the work and counts the times it was asked.
type addsInSeries struct {
	series  library.Series
	desired library.Desired
	asked   *int
	fail    bool
}

func (a addsInSeries) EnsureWork(ctx context.Context, _ int64, external model.ExternalID, _ string) (int64, bool, error) {
	*a.asked++
	if a.fail {
		return 0, false, fmt.Errorf("provider down")
	}
	stored, err := a.series.Upsert(ctx, time.Unix(1_700_000_000, 0).UTC(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Named", SortTitle: "named"},
		IDs:  []library.ExternalIDWrite{{Provider: external.Provider, ExternalID: external.ExternalID}},
	})
	if err != nil {
		return 0, false, err
	}
	_, err = a.desired.EnsureAlbumItem(ctx, library.AlbumRequest{WorkID: stored.WorkID, CategoryID: 1, ProfileID: 1, Monitored: true, RequiredWithoutParts: 1})
	return stored.WorkID, true, err
}

// A unit the match names by provider id is added by the type's ENSURE after IDENTIFY, once per unit and again only when it is not held.
func TestObserve_AWorkTheMatchNamesByIdIsAddedByTheTypesEnsure(t *testing.T) {
	f := newScanFixture(t)
	var asked int
	adder := addsInSeries{series: library.NewSeries(f.opened), desired: library.NewDesired(f.opened), asked: &asked}
	consumer := f.consumer(namesWork{external: model.ExternalID{Provider: "test:work", ExternalID: "w1", Confidence: 0.95}}, func(config *works.ConsumerConfig) {
		config.Adder = adder
	})
	f.observe(t, consumer, f.files(t, "One/01.flac", "Two/01.flac"))
	if got, want := f.linked(t), []string{"One/01.flac test:work=w1", "Two/01.flac test:work=w1"}; !slices.Equal(got, want) {
		t.Errorf("linked %q, want %q", got, want)
	}
	if got := f.rows(t, `SELECT COUNT(*) FROM work`); !slices.Equal(got, []string{"1"}) || asked != 1 {
		t.Errorf("works %v after %d asks, want one work, asked once for two folders", got, asked)
	}
}

// A work that cannot be added leaves its files in Review, not linked and not lost.
func TestObserve_AWorkThatCannotBeAddedLeavesItsFilesInReview(t *testing.T) {
	f := newScanFixture(t)
	var asked int
	consumer := f.consumer(namesWork{external: model.ExternalID{Provider: "test:work", ExternalID: "w1", Confidence: 0.95}}, func(config *works.ConsumerConfig) {
		config.Adder = addsInSeries{series: library.NewSeries(f.opened), asked: &asked, fail: true}
	})
	f.observe(t, consumer, f.files(t, "One/01.flac"))
	if got := f.linked(t); len(got) != 0 {
		t.Errorf("linked %q, want none", got)
	}
	if got := f.rows(t, `SELECT COUNT(*) FROM work`); !slices.Equal(got, []string{"0"}) {
		t.Errorf("works %v, want none", got)
	}
}
