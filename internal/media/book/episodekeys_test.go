package book

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

type newsCategories struct{ kind string }

func (n newsCategories) Category(id int64) (settings.Category, bool) {
	return settings.Category{ID: id, MediaType: "audiobook", Kind: n.kind}, true
}
func (newsCategories) ProfileFor(settings.Category, int64) int64 { return 0 }

type episodeFile struct {
	path, title, date string
	seconds           int
}

func scanEpisodes(t *testing.T, consumer Consumer, fsys fsx.FS, files []episodeFile) {
	t.Helper()
	var batch []scan.Observed
	for _, file := range files {
		absolute := "/lib/" + file.path
		if err := fsys.MkdirAll(absolute[:strings.LastIndex(absolute, "/")], 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := fsys.Create(absolute)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(out, "episode "+file.path)
		_ = out.Close()
		tags := mediatool.Tags{"album": "Daily Lantern", "title": file.title}
		if file.date != "" {
			tags["date"] = file.date
		}
		batch = append(batch, scan.Observed{
			File:  scan.Found{RelPath: file.path, SizeBytes: int64(len("episode " + file.path))},
			Probe: mediatool.Probe{Tags: tags, Measured: mediatool.Measured{Duration: time.Duration(file.seconds) * time.Second}},
		})
	}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: "/lib"}, 5, batch); err != nil {
		t.Fatal(err)
	}
}

func newEpisodeLibrary(t *testing.T) (Consumer, fsx.FS, *store.Store, Service) {
	t.Helper()
	opened := openFollowLibrary(t)
	cl := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(cl)
	service := Service{
		Format: Audiobook, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened), Desired: library.NewDesired(opened),
		Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: cl, Logger: slog.New(slog.DiscardHandler),
	}
	consumer := NewConsumer(ConsumerConfig{
		Resolver: Resolver{Service: service, Categories: newsCategories{kind: "news"}}, FS: fsys, Physical: library.NewPhysical(opened),
		Unidentified: library.NewUnidentified(opened), Service: service, Clock: cl, Logger: slog.New(slog.DiscardHandler),
	})
	return consumer, fsys, opened, service
}

// worksOf answers, per work of the library, how many files it holds, as a sorted list of counts.
func worksOf(t *testing.T, opened *store.Store) []int {
	t.Helper()
	rows, err := opened.Read().QueryContext(t.Context(), `SELECT w.id, (SELECT COUNT(*) FROM work_file f WHERE f.work_id = w.id) FROM work w WHERE w.media_type = 'audiobook' ORDER BY w.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var counts []int
	for rows.Next() {
		var id, count int
		if err := rows.Scan(&id, &count); err != nil {
			t.Fatal(err)
		}
		counts = append(counts, count)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return counts
}

func TestScan_EpisodesOfAConstantTitleAreEachOneWorkAndTwoDownloadsOfOneEpisodeAreOne(t *testing.T) {
	consumer, fsys, opened, _ := newEpisodeLibrary(t)
	var files []episodeFile
	for index := range 10 {
		files = append(files, episodeFile{path: fmt.Sprintf("Daily Lantern/Daily Lantern (3f2a9c1%d-1111-4222-8333-44445555666%d).mp4", index, index), title: "Daily Lantern", seconds: 600 + index*37})
	}
	files = append(files,
		episodeFile{path: "Daily Lantern/Special 2024-03-01.mp3", title: "Special", date: "2024-03-01", seconds: 900},
		episodeFile{path: "Daily Lantern/Special 2024-04-05.mp3", title: "Special", date: "2024-04-05", seconds: 900},
		episodeFile{path: "Daily Lantern/Repeat.mp3", title: "Repeat", date: "2024-05-01", seconds: 1200},
		episodeFile{path: "Daily Lantern/Repeat copy.mp3", title: "Repeat", date: "2024-05-01", seconds: 1201},
		episodeFile{path: "Daily Lantern/Repeat long.mp3", title: "Repeat", date: "2024-05-01", seconds: 3000},
	)
	scanEpisodes(t, consumer, fsys, files)
	counts := worksOf(t, opened)
	ones, twos := 0, 0
	for _, count := range counts {
		switch count {
		case 1:
			ones++
		case 2:
			twos++
		}
	}
	// ten uuid-named episodes, two specials and a same-day repeat of another length stand alone; two downloads of one length share a work.
	if len(counts) != 14 || ones != 13 || twos != 1 {
		t.Errorf("works hold %v files; want 13 single-file works and one holding the duplicate pair", counts)
	}
	scanEpisodes(t, consumer, fsys, files)
	if again := worksOf(t, opened); len(again) != 14 {
		t.Errorf("a second scan gave %d works, want the same 14", len(again))
	}
}

func TestScan_AFullRescanSplitsWhatAnEarlierBuildCollapsedAndEmptiesTheOldWork(t *testing.T) {
	consumer, fsys, opened, service := newEpisodeLibrary(t)
	var files []episodeFile
	for index := range 5 {
		files = append(files, episodeFile{path: fmt.Sprintf("Daily Lantern/Daily Lantern (aa11bb2%d-1111-4222-8333-44445555666%d).mp4", index, index), title: "Daily Lantern", seconds: 500 + index*50})
	}
	// The earlier build keyed every file by the shared title: one work held them all.
	scanEpisodes(t, consumer, fsys, files)
	var ids []int64
	rows, err := opened.Read().QueryContext(t.Context(), `SELECT media_object_id FROM work_file`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(), `DELETE FROM work`); err != nil {
		t.Fatal(err)
	}
	added, err := service.AddStored(t.Context(), AddRequest{CategoryID: 5, Monitor: MonitorNone}, EpisodeBook(EpisodeInfo{Show: "Daily Lantern", Title: "Daily Lantern"}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewSeries(opened).AttachWholeFiles(t.Context(), clock.NewFakeAtEpoch().Now(), added.WorkID, 1, ids); err != nil {
		t.Fatal(err)
	}
	if counts := worksOf(t, opened); len(counts) != 1 || counts[0] != 5 {
		t.Fatalf("before the rescan works hold %v, want one work with all five files", counts)
	}
	scanEpisodes(t, consumer, fsys, files)
	counts := worksOf(t, opened)
	if len(counts) != 5 {
		t.Fatalf("after the rescan works hold %v, want five works and the collapsed one gone", counts)
	}
	for _, count := range counts {
		if count != 1 {
			t.Errorf("works hold %v, want one file each", counts)
		}
	}
}
