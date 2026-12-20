package book

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// knowsNothing is a provider that answers every search with no hits.
type knowsNothing struct{ *fakeOpenLibrary }

func (knowsNothing) Search(context.Context, string, string, int) ([]openlibrary.Doc, error) {
	return nil, nil
}

type ebookLibrary struct{}

func (ebookLibrary) Category(id int64) (settings.Category, bool) {
	return settings.Category{ID: id, MediaType: "ebook"}, true
}
func (ebookLibrary) ProfileFor(settings.Category, int64) int64 { return 3 }

// A book with a readable author and title that no provider knows is kept as an unverified work: counted, never wanted,
// the same work however often it is scanned, and still waiting in Review.
func TestScanKeepsABookNoProviderKnowsAsAnUnverifiedWork(t *testing.T) {
	opened := openFollowLibrary(t)
	cl := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(cl)
	service := Service{
		Format: Ebook, OpenLibrary: knowsNothing{&fakeOpenLibrary{}}, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
		Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: cl,
		Logger: slog.New(slog.DiscardHandler),
	}
	consumer := NewConsumer(ConsumerConfig{
		Matcher: Matcher{Resolver: Resolver{Service: service, Categories: ebookLibrary{}}, FS: fsys}, FS: fsys, Physical: library.NewPhysical(opened),
		Unidentified: library.NewUnidentified(opened), Service: service, Clock: cl, Logger: slog.New(slog.DiscardHandler),
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
	})
	var observed []scan.Observed
	for _, rel := range []string{"Mara Quell/The Moss Atlas.epub", "Mara Quell/The Moss Atlas.pdf", "Mara Quell/.epub"} {
		if err := fsys.MkdirAll("/lib/Mara Quell", 0o755); err != nil {
			t.Fatal(err)
		}
		file, err := fsys.Create("/lib/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(file, "book "+rel)
		_ = file.Close()
		observed = append(observed, scan.Observed{File: scan.Found{RelPath: rel, SizeBytes: int64(len("book " + rel))}, Probe: mediatool.Probe{}})
	}
	for range 2 {
		if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: "/lib"}, 5, observed); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(query string) []string {
		found, err := opened.Read().QueryContext(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = found.Close() }()
		var lines []string
		for found.Next() {
			var a, b string
			if err := found.Scan(&a, &b); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, a+" "+b)
		}
		if err := found.Err(); err != nil {
			t.Fatal(err)
		}
		return lines
	}
	if got, want := rows(`SELECT w.canonical_title, x.provider FROM work w JOIN work_external_id x ON x.work_id = w.id`), []string{"The Moss Atlas local:book"}; !slices.Equal(got, want) {
		t.Errorf("works %q, want %q", got, want)
	}
	if got, want := rows(`SELECT CAST(i.monitored AS TEXT), CAST(i.present_count AS TEXT) FROM desired_item i`), []string{"0 1"}; !slices.Equal(got, want) {
		t.Errorf("items (monitored, present) %q, want %q: unwanted, its file counted", got, want)
	}
	if got := rows(`SELECT CAST(COUNT(*) AS TEXT), 'queued' FROM identification_queue`); !slices.Equal(got, []string{"3 queued"}) {
		t.Errorf("review %q, want the two files and the one naming nothing readable all waiting", got)
	}
}

// A provider that failed answered nothing: the book is not kept as unverified on its account, it is asked again next scan.
func TestScanDoesNotKeepABookAsUnverifiedWhenTheProviderFailed(t *testing.T) {
	opened := openFollowLibrary(t)
	cl := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(cl)
	service := Service{
		Format: Ebook, OpenLibrary: failingSearch{&fakeOpenLibrary{}}, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
		Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: cl,
		Logger: slog.New(slog.DiscardHandler),
	}
	consumer := NewConsumer(ConsumerConfig{
		Matcher: Matcher{Resolver: Resolver{Service: service, Categories: ebookLibrary{}}, FS: fsys}, FS: fsys, Physical: library.NewPhysical(opened),
		Unidentified: library.NewUnidentified(opened), Service: service, Clock: cl, Logger: slog.New(slog.DiscardHandler),
		Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
	})
	rel := "Mara Quell/The Moss Atlas.epub"
	if err := fsys.MkdirAll("/lib/Mara Quell", 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := fsys.Create("/lib/" + rel)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(file, "book")
	_ = file.Close()
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: "/lib"}, 5, []scan.Observed{{File: scan.Found{RelPath: rel, SizeBytes: 4}}}); err != nil {
		t.Fatal(err)
	}
	var works int
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work`).Scan(&works); err != nil || works != 0 {
		t.Errorf("works = %d, %v; want none while the provider is down", works, err)
	}
}

type failingSearch struct{ *fakeOpenLibrary }

func (failingSearch) Search(context.Context, string, string, int) ([]openlibrary.Doc, error) {
	return nil, errors.New("timeout")
}

// A book named by an id in its name is shown by the title the folder reads until the providers' answer is fetched.
func TestABookNamedByAnIdIsShownByItsFolderTitle(t *testing.T) {
	opened := openFollowLibrary(t)
	service := Service{Format: Ebook, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened), Desired: library.NewDesired(opened), Exclusions: library.NewExclusions(opened), Logger: slog.New(slog.DiscardHandler)}
	resolver := Resolver{Service: service, Categories: ebookLibrary{}, TitleOfIDs: func(context.Context, int64, IDs) (string, bool) { return "", false }}
	id, external, _, _ := resolver.Resolve(t.Context(), 5, parsebook.Info{Title: "The Moss Atlas", Author: "Mara Quell", ISBN: "9780000000002"})
	if id != 0 || external == nil || external.Title != "The Moss Atlas" || external.Creator != "Mara Quell" {
		t.Errorf("work %d, identity %+v; want the book named with its title and author", id, external)
	}
}
