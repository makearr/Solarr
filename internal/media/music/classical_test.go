package music_test

import (
	"context"
	"database/sql"
	"log/slog"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A classical album is asked what it performs and its files take the work and movement; another genre is left alone.
func TestClassicalTagging_OnlyAlbumsOfAClassicalGenreByDefault(t *testing.T) {
	fixture := newTagWritebackJob(t, music.TagRoot{ID: 1, Path: "/music", Options: music.TagOptions{FillEmpty: true, Classical: settings.ClassicalAuto}})
	work := identifyFile(t, fixture.opened, "Heka/Lantern Suite/01.m4a", "rg-1", "rel-1")
	source := &creditedReleases{}
	credits := library.NewRecordingCredits(fixture.opened)
	job := music.RecordingCreditsJob{
		Credits: credits, Source: source, Logger: slog.New(slog.DiscardHandler),
		Roots: func(context.Context) ([]music.TagRoot, error) { return fixture.roots, nil },
	}
	run := func() {
		t.Helper()
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
	}
	people := library.NewPeople(fixture.opened)
	genre := func(name string) {
		t.Helper()
		if err := people.AssignGenres(t.Context(), work, "music", []library.GenreLink{{Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	genre("rock opera")
	run()
	if len(source.asked) != 0 {
		t.Fatalf("asked %v for a rock album", source.asked)
	}
	genre("baroque")
	source.works = []musicbrainz.RecordingWork{{Recording: "", WorkID: "part1", Work: "Lantern Suite", Movement: "Dusk", Number: 1, Total: 3}}
	run()
	run()
	if !reflect.DeepEqual(source.asked, []string{"rel-1"}) {
		t.Fatalf("asked %v, want the release once", source.asked)
	}
	stored, err := credits.Works(t.Context(), work)
	want := map[string]library.RecordingWork{"": {WorkID: "part1", Work: "Lantern Suite", Movement: "Dusk", Number: 1, Total: 3}}
	if err != nil || !reflect.DeepEqual(stored, want) {
		t.Fatalf("works = %+v, %v", stored, err)
	}
	// The album's page groups the track under the work it is a movement of.
	var partID int64
	if err := fixture.opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		part, err := queries.CreateWorkPart(ctx, librarydb.CreateWorkPartParams{WorkID: work, MediaRef: "disc1:track1", SortKey: "0001"})
		if err != nil {
			return err
		}
		partID = part.ID
		return queries.LinkWorkPartExternalID(ctx, librarydb.LinkWorkPartExternalIDParams{
			Provider: music.ProviderRecording, ExternalID: "rec-1", PartID: part.ID, Confidence: 1,
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := credits.Answer(t.Context(), library.CreditsToAsk{WorkID: work, ReleaseID: "rel-1"}, nil, []library.RecordingWork{
		{Recording: "rec-1", Work: "Lantern Suite", Number: 1},
	}); err != nil {
		t.Fatal(err)
	}
	detail, err := library.NewWorks(fixture.opened).Detail(t.Context(), work)
	if err != nil || len(detail.Parts) != 1 || detail.Parts[0].Part.ID != partID || detail.Parts[0].Composition == nil || detail.Parts[0].Composition.Work != "Lantern Suite" {
		t.Fatalf("parts = %+v, %v; want the track under its work", detail.Parts, err)
	}
	if err := credits.Answer(t.Context(), library.CreditsToAsk{WorkID: work, ReleaseID: "rel-1"}, []library.RecordingCredit{
		{Role: musicbrainz.RoleComposer, Name: "Ilse Marrow", SortName: "Marrow, Ilse"},
	}, []library.RecordingWork{
		{Recording: "", WorkID: "part1", Work: "Lantern Suite", Movement: "Dusk", Number: 1, Total: 3},
	}); err != nil {
		t.Fatal(err)
	}
	fields := mediatool.Tags{
		"work": "Lantern Suite", "grouping": "Lantern Suite", "movement": "1", "movementtotal": "3", "movementname": "Dusk", "musicbrainz_workid": "part1",
		"composer": "Ilse Marrow", "composersort": "Marrow, Ilse",
	}
	edits := fixture.run(t)
	if len(edits) != 1 {
		t.Fatalf("edits = %v", edits)
	}
	for key, value := range fields {
		if edits[0].Fill[key] != value || edits[0].Set[key] != "" {
			t.Errorf("%s: fill %q, set %q; want it filled with %q", key, edits[0].Fill[key], edits[0].Set[key], value)
		}
	}
	// Writing what the providers say replaces the file's own.
	fixture.roots[0].Options.WriteMetadata = true
	if edits = fixture.run(t); len(edits) != 1 || edits[0].Set["work"] != "Lantern Suite" ||
		edits[0].Fill["composersort"] != "Marrow, Ilse" || edits[0].Set["composersort"] != "" {
		t.Errorf("with metadata written: %+v", edits)
	}
	fixture.roots[0].Options = music.TagOptions{FillEmpty: true, Classical: settings.ClassicalOff}
	for _, edit := range fixture.run(t) {
		if edit.Fill["work"] != "" || edit.Set["work"] != "" {
			t.Errorf("switched off: %+v", edit)
		}
	}
}
