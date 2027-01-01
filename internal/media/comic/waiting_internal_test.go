package comic

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// pausedGCD is comics.org out of requests: at the search, or only at the series' issues.
type pausedGCD struct {
	fakeGCD
	until    time.Time
	atSearch bool
}

func (p pausedGCD) SearchSeries(context.Context, string, int) ([]gcd.Series, bool, error) {
	if p.atSearch {
		return nil, false, &httpx.PausedError{Provider: "gcd", Until: p.until}
	}
	return []gcd.Series{{ID: 7, Name: "Night Harbor", YearBegan: 2003}}, false, nil
}

func (p pausedGCD) Series(context.Context, int) (gcd.Series, error) {
	series := gcd.Series{ID: 7, Name: "Night Harbor", YearBegan: 2003}
	for number := range 40 {
		series.Issues = append(series.Issues, gcd.IssueRef{ID: 100 + number, Number: strconv.Itoa(number + 1)})
	}
	return series, nil
}

func (p pausedGCD) Issues(context.Context, int, int) ([]gcd.Issue, bool, error) {
	return nil, false, &gcd.SpentError{Until: p.until}
}

func TestAScanComicsOrgCannotAnswerWaitsAndKeepsNoHalfSeries(t *testing.T) {
	for name, atSearch := range map[string]bool{"at the search": true, "at the issues": false} {
		t.Run(name, func(t *testing.T) {
			opened := comicStore(t)
			fake := clock.NewFakeAtEpoch()
			until := fake.Now().Add(40 * time.Minute)
			service := serviceOn(opened, Sources{GCD: pausedGCD{until: until, atSearch: atSearch}})
			service.ProvidersOf = func(int64) []string { return []string{settings.ComicSourceGCD} }
			fsys := fsx.NewMem(fake)
			if err := fsys.MkdirAll(scanRoot, 0o755); err != nil {
				t.Fatal(err)
			}
			consumer := NewConsumer(ConsumerConfig{
				FS: fsys, Physical: library.NewPhysical(opened), Unidentified: library.NewUnidentified(opened), Service: service, Clock: fake,
				Identity: library.NewIdentity(opened), Desired: library.NewDesired(opened),
				Matcher: Matcher{Resolver: Resolver{Service: service, Categories: inLibrary{}, DefaultProfileID: 1, Named: NewNamedSeries()}},
			})
			batch := []scan.Observed{scanned(t, fsys, "Night Harbor/Night Harbor 001.cbz", "")}
			ctx := httpx.WithPriority(t.Context(), httpx.PriorityBackground)
			if err := consumer.Observe(ctx, settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, batch); err != nil {
				t.Fatal(err)
			}
			var works, tries, next int64
			if err := opened.Read().QueryRowContext(t.Context(), "SELECT CAST(COUNT(*) AS INTEGER) FROM work").Scan(&works); err != nil {
				t.Fatal(err)
			}
			if err := opened.Read().QueryRowContext(t.Context(), "SELECT tries, next_try_at FROM identification_queue").Scan(&tries, &next); err != nil {
				t.Fatal(err)
			}
			if works != 0 || tries != 0 || next != until.Unix() {
				t.Fatalf("works = %d, tries = %d, next try = %d; want 0, 0, %d", works, tries, next, until.Unix())
			}
		})
	}
}
