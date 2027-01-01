package library_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestLearned_Teach(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	rules := library.NewLearned(opened)
	correction := library.Teaching{
		CategoryID: 1, Names: []string{"Harbour.Lights.2001.1080p.BluRay.mkv"}, Provider: "tmdb", ExternalID: "7", Origin: learned.OriginReview,
	}
	teach := func(c library.Teaching) {
		t.Helper()
		if err := rules.Teach(ctx, opened.Now(), c); err != nil {
			t.Fatal(err)
		}
	}
	teach(correction)
	// The newest word wins.
	correction.ExternalID = "8"
	teach(correction)
	held, err := rules.Lookup(ctx, 1, []string{"harbour lights 2001 1080p bluray", "harbour lights 2001"})
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 2 || held[0].ExternalID != "8" || held[0].Kind != learned.KindName || held[1].Kind != learned.KindPattern {
		t.Fatalf("rules = %+v", held)
	}
	if other, err := rules.Lookup(ctx, 2, []string{"harbour lights 2001"}); err != nil || len(other) != 0 {
		t.Fatalf("another library sees %+v, %v", other, err)
	}

	// The same correction in a second library suggests a rule for all, which holds only once confirmed.
	correction.CategoryID = 2
	teach(correction)
	all, err := rules.List(ctx, learned.Filter{}, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var suggested []learned.Rule
	for _, rule := range all {
		if rule.State == learned.StateSuggested {
			suggested = append(suggested, rule)
		}
	}
	if len(suggested) != 2 || suggested[0].CategoryID != nil {
		t.Fatalf("suggested = %+v", suggested)
	}
	if third, err := rules.Lookup(ctx, 3, []string{"harbour lights 2001"}); err != nil || len(third) != 0 {
		t.Fatalf("a suggestion applies: %+v, %v", third, err)
	}
	if found, err := rules.List(ctx, learned.Filter{State: learned.StateSuggested, Words: "HARBOUR"}, 0, 100); err != nil || len(found) != 2 {
		t.Fatalf("filtered = %+v, %v", found, err)
	}
	if found, err := rules.List(ctx, learned.Filter{CategoryID: 2}, 0, 100); err != nil || len(found) != 2 {
		t.Fatalf("one library = %+v, %v", found, err)
	}
	if err := rules.Answer(ctx, suggested[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if third, err := rules.Lookup(ctx, 3, []string{"harbour lights 2001", "harbour lights 2001 1080p bluray"}); err != nil || len(third) != 1 {
		t.Fatalf("a confirmed rule does not apply: %+v, %v", third, err)
	}
	if err := rules.Forget(ctx, suggested[0].ID); err != nil {
		t.Fatal(err)
	}
	if third, err := rules.Lookup(ctx, 3, []string{"harbour lights 2001"}); err != nil || len(third) != 0 {
		t.Fatalf("an undone rule still applies: %+v, %v", third, err)
	}
}

func TestLearned_Kin(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO person (id, name, sort_name, added_at) VALUES (1, 'Ada Invented', 'Invented, Ada', 0)`,
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at, lead_person_id) VALUES
			(1, 'movie', 'One', 'One', 0, 0, NULL), (2, 'movie', 'Two', 'Two', 0, 0, NULL), (3, 'movie', 'Three', 'Three', 0, 0, 1),
			(4, 'movie', 'Four', 'Four', 0, 0, 1)`,
		`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('p', '2', 2, 0)`,
		`INSERT INTO collection (id, media_type, name, kind, source, added_at) VALUES (1, 'movie', 'Saga', 'franchise', 's', 0),
			(2, 'movie', 'Mine', 'custom', 'user', 0)`,
		// Two works a person said are unrelated, and two stated related.
		`INSERT INTO relationship (from_type, from_id, to_type, to_id, kind) VALUES ('work', 3, 'work', 1, 'unrelated_series'),
			('work', 4, 'work', 1, 'related_series')`,
		`INSERT INTO work_part (work_id, media_ref) VALUES (4, 's01e01')`,
		`INSERT INTO collection_member (collection_id, work_id, part_id, ord) VALUES (1, 1, 0, 1), (1, 2, 0, 2), (2, 1, 0, 1), (2, 3, 0, 2)`,
	} {
		if _, err := opened.WriteDB().ExecContext(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	three, four := int64(3), int64(4)
	candidates := []model.Identification{
		{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "2"}}, {WorkID: &three}, {WorkID: &four},
		{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "unknown"}},
	}
	got, err := library.NewLearned(opened).Kin(context.Background(), candidates, []int64{1, 4})
	if err != nil {
		t.Fatal(err)
	}
	// A person's own collection (2) says nothing; the maker is shared with another work only.
	if want := []learned.Tie{{Work: 2, Related: true}, {Work: 3, Maker: true}, {Work: 4, Parted: true, Related: true}, {}}; !reflect.DeepEqual(got, want) {
		t.Errorf("ties = %+v, want %+v", got, want)
	}
}

func TestPruneParts_HoldsALargeLossUntilAccepted(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Harbour', 'Harbour', 0, 0)`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'q', 0)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, created_at) VALUES (1, 4, 'a.mkv', 'hardlink', 0)`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 0)`,
		`INSERT INTO work_part (work_id, media_ref) VALUES (1, 's01e01'), (1, 's01e02')`,
	} {
		if _, err := opened.WriteDB().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	series, listed := library.NewSeries(opened), library.NewFindings(opened, clock.NewFake(time.Unix(1_000_000, 0)))
	prune := func() error {
		_, err := series.PruneParts(ctx, 1, map[string]bool{"s01e01": true}, 0.25)
		return err
	}
	if err := prune(); !errors.Is(err, library.ErrPruneTooLarge) {
		t.Fatalf("a large loss = %v", err)
	}
	found, err := listed.List(ctx, library.FindingFilter{State: findings.Open, Checks: []findings.Key{findings.PartsLost}, RootFolderIDs: []int64{4}}, 0, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("finding = %+v, %v", found, err)
	}
	if _, err := listed.Move(ctx, found[0].ID, findings.Open, findings.Fixed, findings.Accepted, ""); err != nil {
		t.Fatal(err)
	}
	if err := prune(); err != nil {
		t.Fatalf("an accepted loss = %v", err)
	}
}

func TestSeriesUpsert_HoldsAnotherWorksTitle(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	series, listed := library.NewSeries(opened), library.NewFindings(opened, clock.NewFake(time.Unix(1_000_000, 0)))
	write := func(title string, year int64, refreshOf int64) library.SeriesWrite {
		return library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: title, SortTitle: title}, Year: &year, RefreshOf: refreshOf,
			IDs: []library.ExternalIDWrite{{Provider: "p", ExternalID: "1"}},
		}
	}
	created, err := series.Upsert(ctx, opened.Now(), write("Harbour Lights", 1990, 0))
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
	title := func() (title string) {
		t.Helper()
		if err := opened.Read().QueryRowContext(ctx, `SELECT canonical_title FROM work WHERE id = ?`, created.WorkID).Scan(&title); err != nil {
			t.Fatal(err)
		}
		return title
	}
	refresh := func() {
		t.Helper()
		if _, err := series.Upsert(ctx, opened.Now(), write("Paper Moth", 2015, created.WorkID)); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	found, err := listed.List(ctx, library.FindingFilter{State: findings.Open, Checks: []findings.Key{findings.TitleChanged}, RootFolderIDs: []int64{4}}, 0, 10)
	if err != nil || len(found) != 1 || title() != "Harbour Lights" {
		t.Fatalf("held: title %q, findings %+v, %v", title(), found, err)
	}
	if _, err := listed.Move(ctx, found[0].ID, findings.Open, findings.Fixed, findings.Accepted, ""); err != nil {
		t.Fatal(err)
	}
	refresh()
	row := func() (got string) {
		t.Helper()
		if err := opened.Read().QueryRowContext(ctx, `SELECT canonical_title || '|' || sort_title || '|' || year FROM work WHERE id = ?`, created.WorkID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if want := "Paper Moth|Paper Moth|2015"; row() != want {
		t.Errorf("an accepted change wrote %q, want what the finding showed as new, %q", row(), want)
	}
	// A plain refresh corrects a year, which an add never does.
	if _, err := series.Upsert(ctx, opened.Now(), write("Paper Moth", 2016, created.WorkID)); err != nil || row() != "Paper Moth|Paper Moth|2016" {
		t.Errorf("a refresh with another year: %q, %v", row(), err)
	}
	if _, err := series.Upsert(ctx, opened.Now(), write("Paper Moth", 1999, 0)); err != nil || row() != "Paper Moth|Paper Moth|2016" {
		t.Errorf("an add overwrote the year: %q, %v", row(), err)
	}
	if _, err := series.Upsert(ctx, opened.Now(), write("Quiet Orchard", 1950, created.WorkID)); err != nil {
		t.Fatal(err)
	}
	if title() != "Paper Moth" {
		t.Errorf("accepting one change lets the next one through: %q", title())
	}
}

// A file taken off a series says nothing of the series' other files.
func TestLearned_Teach_RefusalOfOneEpisode(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (9, 'tv', 'Harbour Lights', 'h', 0, 0)`,
		`INSERT INTO work_part (work_id, media_ref) VALUES (9, 's01e01')`,
		`INSERT INTO work_part (work_id, media_ref) VALUES (9, 's01e02')`,
	} {
		if _, err := opened.WriteDB().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	rules := library.NewLearned(opened)
	err := rules.Teach(ctx, opened.Now(), library.Teaching{
		CategoryID: 1, Names: []string{"Harbour Lights"}, Alone: []string{"Harbour.Lights.S01E01.mkv"}, WorkID: 9, Refuses: true,
		Origin: learned.OriginUnmatch,
	})
	if err != nil {
		t.Fatal(err)
	}
	held, err := rules.List(ctx, learned.Filter{}, 0, 10)
	if err != nil || len(held) != 1 || held[0].Kind != learned.KindName || held[0].Key != "harbour lights s01e01" {
		t.Fatalf("rules = %+v, %v", held, err)
	}
}

// A corrected "Maker - Title" name suggests the maker's other name, which holds only while the rule does.
func TestLearned_AliasSuggestion(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO person (id, name, sort_name, added_at) VALUES (3, 'The Lantern Makers', 'l', 0)`,
		`INSERT INTO work (id, media_type, canonical_title, sort_title, lead_person_id, added_at, updated_at) VALUES (9, 'music', 'Quiet Orchard', 'q', 3, 0, 0)`,
	} {
		if _, err := opened.WriteDB().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	rules := library.NewLearned(opened)
	err := rules.Teach(ctx, opened.Now(), library.Teaching{
		CategoryID: 1, Names: []string{"Lantern.Mkrs-Quiet.Orchard-2004-GRP"}, WorkID: 9, Origin: learned.OriginReview,
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := rules.List(ctx, learned.Filter{State: learned.StateSuggested}, 0, 10)
	if err != nil || len(found) != 1 || found[0].Kind != learned.KindAlias || found[0].Shown != "Lantern.Mkrs" {
		t.Fatalf("suggested = %+v, %v", found, err)
	}
	aliases := func() (count int) {
		if err := opened.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM person_alias WHERE person_id = 3`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if aliases() != 0 {
		t.Fatal("a suggestion added the name")
	}
	if err := rules.Answer(ctx, found[0].ID, true); err != nil || aliases() != 1 {
		t.Fatalf("confirmed: %d aliases, %v", aliases(), err)
	}
	if err := rules.Forget(ctx, found[0].ID); err != nil || aliases() != 0 {
		t.Fatalf("undone: %d aliases, %v", aliases(), err)
	}
}

// A rescan that reads a file as another series leaves it where it is and lists both titles.
func TestPhysical_HoldSwitched(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Harbour Lights', 'h', 0, 0)`,
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (2, 'tv', 'Paper Moth', 'p', 0, 0)`,
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (3, 'tv', 'Unsorted', 'u', 0, 0)`,
		`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('local:series', 'u', 3, 0)`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'q', 0)`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (2, 1, 'r', 0)`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 0)`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (3, 2, 0)`,
	} {
		if _, err := opened.WriteDB().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	held := func(placing library.Placing) bool {
		t.Helper()
		got, err := library.NewPhysical(opened).HoldSwitched(ctx, 1000, 4, []library.Placing{placing})
		if err != nil {
			t.Fatal(err)
		}
		return got[placing.MediaObjectID]
	}
	if held(library.Placing{MediaObjectID: 1, WorkID: 1}) || held(library.Placing{MediaObjectID: 1, Title: "The Harbour Lights"}) {
		t.Error("the same series is held")
	}
	if held(library.Placing{MediaObjectID: 2, WorkID: 2}) {
		t.Error("a file of an unverified placeholder is held")
	}
	if !held(library.Placing{MediaObjectID: 1, WorkID: 2, Title: "Paper Moth"}) {
		t.Fatal("another series is not held")
	}
	found, err := library.NewFindings(opened, clock.NewFake(time.Unix(1000, 0))).List(ctx,
		library.FindingFilter{State: findings.Open, Checks: []findings.Key{findings.WorkSwitched}, RootFolderIDs: []int64{4}}, 0, 10)
	if err != nil || len(found) != 1 || found[0].WorkID != 1 {
		t.Fatalf("findings = %+v, %v", found, err)
	}
}

// A unit written down and not decided yet is queued for nobody: it is still being identified.
func TestImportSessions_CountsTheUndecidedApart(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	session, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/in", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := sessions.AddUnits(t.Context(), session, []library.NewUnit{{RelPath: "a", Reason: model.ReasonIdentifying}, {RelPath: "b", Reason: model.ReasonIdentifying}})
	if err != nil {
		t.Fatal(err)
	}
	counts := func(queued, identifying int64) {
		t.Helper()
		got, err := sessions.Get(t.Context(), session)
		if err != nil || got.UnitsTotal != 2 || got.UnitsQueued != queued || got.UnitsIdentifying() != identifying {
			t.Fatalf("session = %+v (identifying %d), %v; want 2 units, %d queued, %d identifying", got, got.UnitsIdentifying(), err, queued, identifying)
		}
	}
	counts(0, 2)
	if err := sessions.SetUnitDecisions(t.Context(), session, []library.UnitDecision{{UnitID: ids[0], Decision: library.UnitQueue, Reason: "no match"}}); err != nil {
		t.Fatal(err)
	}
	counts(1, 1)
}

// A held change the next refresh no longer brings closes its finding, also when the work has lost its files meanwhile.
func TestPruneParts_AFindingWhoseChangeWentAwayCloses(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	exec := func(statements ...string) {
		t.Helper()
		for _, statement := range statements {
			if _, err := opened.WriteDB().ExecContext(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Harbour', 'Harbour', 0, 0)`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'q', 0)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, created_at) VALUES (1, 4, 'a.mkv', 'hardlink', 0)`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 0)`,
		`INSERT INTO work_part (work_id, media_ref) VALUES (1, 's01e01'), (1, 's01e02')`,
	)
	series, listed := library.NewSeries(opened), library.NewFindings(opened, clock.NewFake(time.Unix(1_000_000, 0)))
	of := func(state findings.State) []library.Finding {
		t.Helper()
		found, err := listed.List(ctx, library.FindingFilter{State: state, Checks: []findings.Key{findings.PartsLost}, RootFolderIDs: []int64{0, 4}}, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if _, err := series.PruneParts(ctx, 1, map[string]bool{"s01e01": true}, 0.25); !errors.Is(err, library.ErrPruneTooLarge) {
		t.Fatalf("a large loss = %v", err)
	}
	exec(`DELETE FROM work_file`)
	if _, err := series.PruneParts(ctx, 1, map[string]bool{"s01e01": true, "s01e02": true}, 0.25); err != nil {
		t.Fatal(err)
	}
	fixed := of(findings.Fixed)
	if len(of(findings.Open)) != 0 || len(fixed) != 1 || fixed[0].Resolution != findings.ResolvedPassed || fixed[0].ResolvedAt == 0 {
		t.Errorf("open %v, fixed %+v; want it closed as gone by itself", of(findings.Open), fixed)
	}
}
