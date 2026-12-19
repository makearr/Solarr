package music_test

import (
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// recordedFiles registers files and answers them as a round the shared consumer recorded, each on workID as claim says.
func recordedFiles(t *testing.T, physical library.Physical, workID int64, unverified bool, lead string, claims map[string]batch.PartClaim) []works.RecordedFile {
	t.Helper()
	var relPaths []string
	for relPath := range claims {
		relPaths = append(relPaths, relPath)
	}
	slices.Sort(relPaths)
	files := make([]library.PhysicalFile, len(relPaths))
	for i, relPath := range relPaths {
		files[i] = library.PhysicalFile{RelPath: relPath, SizeBytes: 100, QuickHash: "hash of " + relPath}
	}
	registered, err := physical.RegisterBatch(t.Context(), 1, files)
	if err != nil {
		t.Fatal(err)
	}
	recorded := make([]works.RecordedFile, len(relPaths))
	for i, relPath := range relPaths {
		claim := claims[relPath]
		recorded[i] = works.RecordedFile{
			Observed:      scan.Observed{File: scan.Found{RelPath: relPath, SizeBytes: 100}, Probe: mediatool.Probe{}},
			MediaObjectID: registered[i].MediaObjectID, WorkID: workID, Unverified: unverified,
			Match: batch.FileMatch{Work: &batch.FileWork{External: model.ExternalID{Provider: music.ProviderReleaseGroup}, Lead: lead}, Claim: &claim},
		}
	}
	return recorded
}

func TestAfterRecord_WantsTheAlbumAndAlignsItsFilesByWhatTheyClaim(t *testing.T) {
	consumer, opened, _ := newConsumerWithDiscovery(t, settings.MonitorDiscoveredMonitored)
	work := resolveWorkFromFile(t, opened, releaseGroupMBID, "seed/known.flac")
	createWorkPart(t, opened, work, "disc1:track1", "00010001", "Sesoge")
	createWorkPart(t, opened, work, "disc1:track2", "00010002", "Zosidedu Bukerez")
	files := recordedFiles(t, library.NewPhysical(opened), work, false, "", map[string]batch.PartClaim{
		"KI Pecezinu/a.flac": {Group: 1, Position: 2, PositionFrom: "tag", Title: "Zosidedu Bukerez"},
		"KI Pecezinu/b.flac": {Group: 1, Position: 1, PositionFrom: "tag", Title: "Sesoge"},
	})
	// A file linked to no work is no album's.
	files = append(files, recordedFiles(t, library.NewPhysical(opened), 0, false, "", map[string]batch.PartClaim{"Loose/c.flac": {Position: 1}})...)
	// Nor is a file whose place on its album nothing claims.
	unclaimed := recordedFiles(t, library.NewPhysical(opened), work, false, "", map[string]batch.PartClaim{"KI Pecezinu/d.flac": {}})
	unclaimed[0].Match.Claim = nil
	files = append(files, unclaimed...)

	if err := music.AfterRecordOf(consumer)(t.Context(), works.Recorded{CategoryID: discoveryCategoryID, Files: files}); err != nil {
		t.Fatal(err)
	}

	got := rowsOf(t, opened, `SELECT lp.rel_path, f.media_ref, d.monitored FROM desired_item_file f JOIN desired_item d ON d.id = f.desired_item_id
		JOIN library_path lp ON lp.media_object_id = f.media_object_id ORDER BY 1`)
	if want := []string{"KI Pecezinu/a.flac disc1:track2 1", "KI Pecezinu/b.flac disc1:track1 1"}; !slices.Equal(got, want) {
		t.Errorf("aligned %q, want %q", got, want)
	}
	claims := rowsOf(t, opened, `SELECT track, title FROM file_track_claim ORDER BY 1`)
	if want := []string{"1 Sesoge", "2 Zosidedu Bukerez"}; !slices.Equal(claims, want) {
		t.Errorf("claims %q, want %q", claims, want)
	}
}

func TestAfterRecord_CreditsAnUnverifiedAlbumToItsArtistOnly(t *testing.T) {
	opened, fsys, fake := newTestLibrary(t)
	people := library.NewPeople(opened)
	consumer := music.NewConsumer(music.ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened), Unidentified: library.NewUnidentified(opened),
		Clock: fake, Logger: slog.New(slog.DiscardHandler), People: &people,
	})
	physical := library.NewPhysical(opened)
	unverified := resolveWorkFromFile(t, opened, "local-key", "seed/odd.flac")
	identified := resolveWorkFromFile(t, opened, releaseGroupMBID, "seed/known.flac")
	nameless := resolveWorkFromFile(t, opened, "local-other", "seed/nameless.flac")
	files := slices.Concat(
		recordedFiles(t, physical, unverified, true, "Heka Darn", map[string]batch.PartClaim{"Odd/01.flac": {}}),
		recordedFiles(t, physical, identified, false, "Someone Else", map[string]batch.PartClaim{"Known/01.flac": {}}),
		recordedFiles(t, physical, unverified, true, "", map[string]batch.PartClaim{"Odd/02.flac": {}}),
		// An unverified album nobody's tags or folder name an artist of is credited to nobody.
		recordedFiles(t, physical, nameless, true, "", map[string]batch.PartClaim{"Nameless/01.flac": {}}),
	)
	if err := music.AfterRecordOf(consumer)(t.Context(), works.Recorded{Files: files}); err != nil {
		t.Fatal(err)
	}
	got := rowsOf(t, opened, `SELECT p.name, c.work_id, c.role FROM credit c JOIN person p ON p.id = c.person_id`)
	if want := []string{"Heka Darn " + fmt.Sprint(unverified) + " artist"}; !slices.Equal(got, want) {
		t.Errorf("credits %q, want %q", got, want)
	}
}

// rowsOf answers a query's rows as text, one line per row.
func rowsOf(t *testing.T, opened *store.Store, query string) []string {
	t.Helper()
	rows, err := opened.Read().QueryContext(t.Context(), query)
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
		fields := make([]string, len(values))
		for i, value := range values {
			fields[i] = value.String
		}
		lines = append(lines, strings.Join(fields, " "))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}
