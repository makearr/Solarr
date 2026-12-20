package book

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// oneEpisodeFeed knows a show whose feed lists one episode.
type oneEpisodeFeed struct{}

func (oneEpisodeFeed) Search(_ context.Context, title string, _ int) ([]podcast.Show, error) {
	return []podcast.Show{{ID: 1, Title: title, FeedURL: "https://feeds.example/daily"}}, nil
}

func (oneEpisodeFeed) ReadFeed(context.Context, string) (podcast.Feed, error) {
	return podcast.Feed{Title: "Daily Lantern", Episodes: []podcast.Episode{{GUID: "solo-guid", Title: "Solo Episode", Date: "2024-06-01"}}}, nil
}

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
		Shows:  &ShowCache{Source: oneEpisodeFeed{}},
		Format: Audiobook, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened), Desired: library.NewDesired(opened),
		Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: cl, Logger: slog.New(slog.DiscardHandler),
	}
	consumer := NewConsumer(ConsumerConfig{
		Matcher: Matcher{Resolver: Resolver{Service: service, Categories: newsCategories{kind: "news"}}, FS: fsys}, FS: fsys, Physical: library.NewPhysical(opened),
		Unidentified: library.NewUnidentified(opened), Service: service, Clock: cl, Logger: slog.New(slog.DiscardHandler),
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
	})
	return consumer, fsys, opened, service
}

// episodesOf answers the show works of the library and, per episode part, how many files it holds, as sorted counts.
func episodesOf(t *testing.T, opened *store.Store) (shows int, perPart []int) {
	t.Helper()
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work WHERE media_type = 'audiobook' AND subtype = 'Show'`).Scan(&shows); err != nil {
		t.Fatal(err)
	}
	rows, err := opened.Read().QueryContext(t.Context(), `SELECT p.id, (SELECT COUNT(DISTINCT f.media_object_id) FROM desired_item_file f JOIN desired_item i ON i.id = f.desired_item_id WHERE i.work_id = p.work_id AND f.media_ref = p.media_ref) FROM work_part p ORDER BY p.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, count int
		if err := rows.Scan(&id, &count); err != nil {
			t.Fatal(err)
		}
		perPart = append(perPart, count)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return shows, perPart
}

func groupsOf(t *testing.T, opened *store.Store) []string {
	t.Helper()
	rows, err := opened.Read().QueryContext(t.Context(), `SELECT media_ref FROM desired_item WHERE satisfaction_kind = 'SET' ORDER BY media_ref`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var refs []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			t.Fatal(err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return refs
}

func TestScan_EpisodesOfAConstantTitleAreEachOnePartOfOneShowAndTwoDownloadsOfOneEpisodeAreOne(t *testing.T) {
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
	shows, perPart := episodesOf(t, opened)
	ones, twos := 0, 0
	for _, count := range perPart {
		switch count {
		case 1:
			ones++
		case 2:
			twos++
		}
	}
	// ten uuid-named episodes, two specials and a same-day repeat of another length stand alone; two downloads of one length share a part.
	if shows != 1 || len(perPart) != 14 || ones != 13 || twos != 1 {
		t.Errorf("%d shows with parts holding %v files; want one show, 13 single-file parts and one holding the duplicate pair", shows, perPart)
	}
	if groups := groupsOf(t, opened); !reflect.DeepEqual(groups, []string{"y0000", "y2024"}) {
		t.Errorf("groups = %v, want the undated files apart from the year 2024", groups)
	}
	scanEpisodes(t, consumer, fsys, files)
	if _, again := episodesOf(t, opened); len(again) != 14 {
		t.Errorf("a second scan gave %d parts, want the same 14", len(again))
	}
}

func TestScan_ATitleSharedWithAFileOfAnEarlierBatchIsNotUnique(t *testing.T) {
	consumer, fsys, opened, _ := newEpisodeLibrary(t)
	// The feed knows "Solo Episode" once; two files carry that title in two different batches.
	scanEpisodes(t, consumer, fsys, []episodeFile{{path: "Daily Lantern/a.mp3", title: "Solo Episode", seconds: 600}})
	scanEpisodes(t, consumer, fsys, []episodeFile{{path: "Daily Lantern/b.mp3", title: "Solo Episode", seconds: 600}})
	if shows, perPart := episodesOf(t, opened); shows != 1 || len(perPart) != 2 {
		t.Errorf("%d shows with parts %v, want one show with two parts: the second file's title was already the first's", shows, perPart)
	}
}

func TestScan_AShowThePersonRemovedIsPassedBy(t *testing.T) {
	consumer, fsys, opened, service := newEpisodeLibrary(t)
	ids := []library.ExternalIDWrite{{Provider: service.Format.Provider(ProviderPodcast), ExternalID: PersonKey("Daily Lantern")}}
	if err := service.Exclusions.Exclude(t.Context(), clock.NewFakeAtEpoch().Now(), "audiobook", "Daily Lantern", ids); err != nil {
		t.Fatal(err)
	}
	scanEpisodes(t, consumer, fsys, []episodeFile{{path: "Daily Lantern/a.mp3", title: "A", seconds: 600}})
	if shows, perPart := episodesOf(t, opened); shows != 0 || len(perPart) != 0 {
		t.Errorf("%d shows and parts %v, want nothing stored for a removed show", shows, perPart)
	}
}

func TestRename_AShowsEpisodeFilesAreNamedUnderTheShow(t *testing.T) {
	consumer, fsys, opened, service := newEpisodeLibrary(t)
	scanEpisodes(t, consumer, fsys, []episodeFile{{path: "Elsewhere/a.mp3", title: "Solo Episode", seconds: 600}})
	var workID, objectID int64
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT work_id, media_object_id FROM work_file`).Scan(&workID, &objectID); err != nil {
		t.Fatal(err)
	}
	cfg := RenameConfig{Format: Audiobook, Reader: service.Reader, Clock: clock.NewFakeAtEpoch()}
	files := []renamejob.File{{FileOnRoot: library.FileOnRoot{MediaObjectID: objectID, RelPath: "Elsewhere/a.mp3"}, WorkID: workID}, {FileOnRoot: library.FileOnRoot{MediaObjectID: objectID + 99, RelPath: "x.mp3"}}}
	got, err := cfg.NameFiles(t.Context(), settings.Category{ID: 5, Kind: "news"}, workID, files)
	if err != nil {
		t.Fatal(err)
	}
	want := []renamejob.Named{{MediaObjectID: objectID, RelPath: "Daily Lantern/Solo Episode.mp3"}}
	if len(got) == 1 {
		got[0].Warnings = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("named = %+v, want %+v", got, want)
	}
}
