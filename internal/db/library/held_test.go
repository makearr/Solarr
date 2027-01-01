package library_test

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestHeldChange_AlwaysShowsWhatIsHeld(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	series, listed := library.NewSeries(opened), library.NewFindings(opened, clock.NewFake(time.Unix(1_000_000, 0)))
	write := func(title string, refreshOf int64) library.SeriesWrite {
		// Another year with another title is what reads like another work.
		year := map[string]int64{"Harbour Lights": 1990, "Paper Moth": 2015, "Paper Moth Again": 2015, "Quiet Orchard": 1950, "Copper Kettle": 1930}[title]
		return library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: title, SortTitle: title}, Year: &year, RefreshOf: refreshOf,
			IDs: []library.ExternalIDWrite{{Provider: "p", ExternalID: "1"}},
		}
	}
	created, err := series.Upsert(ctx, opened.Now(), write("Harbour Lights", 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'q', 0)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, created_at) VALUES (1, 4, 'a.mkv', 'hardlink', 0)`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 0)`,
	} {
		if _, err := opened.WriteDB().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	refresh := func(title string) {
		t.Helper()
		if _, err := series.Upsert(ctx, opened.Now(), write(title, created.WorkID)); err != nil {
			t.Fatal(err)
		}
	}
	// open is the "new" side of the one open finding, "" when none is open.
	open := func() (library.Finding, string) {
		t.Helper()
		found, err := listed.List(ctx, library.FindingFilter{State: findings.Open, Checks: []findings.Key{findings.TitleChanged}, RootFolderIDs: []int64{4}}, 0, 10)
		if err != nil || len(found) > 1 {
			t.Fatalf("findings = %+v, %v", found, err)
		}
		if len(found) == 0 {
			return library.Finding{}, ""
		}
		for _, fact := range found[0].Evidence {
			if fact.Key == "new" {
				return found[0], fact.Value
			}
		}
		return found[0], "?"
	}
	answer := func(to findings.State, resolution string) {
		t.Helper()
		found, _ := open()
		if _, err := listed.Move(ctx, found.ID, findings.Open, to, resolution, ""); err != nil {
			t.Fatal(err)
		}
	}
	shows := func(step, want string) {
		t.Helper()
		if _, got := open(); got != want {
			t.Errorf("%s: open finding is for %q, want %q", step, got, want)
		}
	}

	refresh("Paper Moth")
	shows("held", "Paper Moth (2015)")
	answer(findings.Fixed, findings.Accepted)
	refresh("Paper Moth")
	shows("accepted and written", "")
	refresh("Quiet Orchard")
	shows("held again after an accept", "Quiet Orchard (1950)")

	answer(findings.Dismissed, findings.Accepted)
	refresh("Quiet Orchard")
	shows("keep old, the same change", "")
	refresh("Copper Kettle")
	shows("keep old, another change", "Copper Kettle (1930)")

	// Closed because the change went away, then the same one comes back at once.
	refresh("Paper Moth Again")
	shows("passed", "")
	refresh("Copper Kettle")
	shows("back after passing", "Copper Kettle (1930)")
}
