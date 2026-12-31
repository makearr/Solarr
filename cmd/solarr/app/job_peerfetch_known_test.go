package app

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// A paired instance's files are staged under a number; the import is told the item and guesses nothing from that name.
func TestPeerFilesArePlacedOnTheirItemForEveryType(t *testing.T) {
	ctx := t.Context()
	// One server a row: a series' episode placed by one row would be nothing new to the next.
	var p *process
	exec := func(query string, args ...any) { syncExec(t, p.library, query, args...) }

	// seed answers the desired item of a wanted work of one type.
	work := func(t *testing.T, id int64, mediaType, title, part string, category settings.Category) int64 {
		exec(`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (?, ?, ?, ?, 1, 1)`, id, mediaType, title, title)
		exec(`INSERT INTO work_external_id (work_id, provider, external_id, confidence, first_seen_at) VALUES (?, 'invented', ?, 1, 1)`, id, title)
		if part != "" {
			exec(`INSERT INTO work_part (work_id, media_ref, sort_key, monitored) VALUES (?, ?, ?, 1)`, id, part, part)
		}
		exec(`INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored, satisfaction_kind, required_count) VALUES (?, ?, ?, ?, 'MISSING', 1, 'SET', 1)`,
			id, id, category.ID, profileNamed(t, p.cache.Snapshot(), "Any"))
		return id
	}
	series := func(t *testing.T, _ int64, _, _, _ string, category settings.Category) int64 {
		service := tv.Service{
			Skyhook: goldenSkyhook{}, TVmaze: goldenTVmaze{}, TMDB: goldenTMDB{}, Series: library.NewSeries(p.library),
			Exclusions: library.NewExclusions(p.library), Reader: library.NewSeriesReader(p.library), Desired: library.NewDesired(p.library), Clock: clock.NewFake(goldenSeededAt),
		}
		added, err := service.Add(ctx, tv.AddRequest{IDs: tv.IDs{TVDB: 9001}, CategoryID: category.ID, Monitor: tv.MonitorAll, ProfileID: profileNamed(t, p.cache.Snapshot(), "Any")})
		if err != nil {
			t.Fatal(err)
		}
		var item int64
		if err := p.library.Read().QueryRowContext(ctx, `SELECT id FROM desired_item WHERE work_id = ? AND category_id = ? AND media_ref = 's01'`, added.WorkID, category.ID).Scan(&item); err != nil {
			t.Fatal(err)
		}
		return item
	}
	// An anime file counts its episodes through the whole series.
	anime := func(t *testing.T, id int64, mediaType, title, part string, category settings.Category) int64 {
		item := series(t, id, mediaType, title, part, category)
		for scheme, ref := range map[string]string{"scene": "s01:e01", "scene_absolute": "14"} {
			exec(`INSERT INTO alt_numbering (part_id, scheme, provider, alt_ref) SELECT p.id, ?, 'thexem', ? FROM work_part p
				JOIN desired_item d ON d.work_id = p.work_id WHERE d.id = ? AND p.media_ref = 's01:e01'`, scheme, ref, item)
		}
		return item
	}

	for at, row := range []struct {
		name, mediaType, file string
		seed                  func(*testing.T, int64, string, string, string, settings.Category) int64
		title, part           string
	}{
		{"series, season folder", "tv", "The Marble Stations/Season 01/The Marble Stations - S01E01.mkv", series, "", ""},
		{"series, a file named for its number only", "tv", "Season 01/02.mkv", series, "", ""},
		{"anime numbering", "tv", "[Grp] The Marble Stations/[Grp] The Marble Stations - 14 [1080p].mkv", anime, "", ""},
		{"film", "movie", "v1/video.mkv", work, "Invented Harbour", ""},
		{"book", "book", "v1/book.epub", work, "Invented Almanac", ""},
		{"comic", "comic", "v1/001.cbz", work, "Invented Skies", "1"},
	} {
		t.Run(row.name, func(t *testing.T) {
			p = newGoldenServer(t).process
			dir := t.TempDir()
			category, err := p.cache.CreateCategory(ctx, row.mediaType, row.name, 10)
			if err != nil {
				t.Fatal(err)
			}
			root, err := p.cache.CreateRootFolder(ctx, dir, row.name)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.cache.AttachRootFolder(ctx, settings.CategoryRoot{CategoryID: category.ID, RootFolderID: root.ID, Weight: 1, AcceptsNew: true}); err != nil {
				t.Fatal(err)
			}
			if err := p.cache.SetRootFolderCapacity(ctx, root.ID, settings.RootFolderCapacity{Writable: true, TotalBytes: 1 << 40, FreeBytes: 1 << 40}); err != nil {
				t.Fatal(err)
			}
			item := row.seed(t, int64(9000+at), row.mediaType, row.title, row.part, category)
			// The folder's name is the item's number, which a series reader took for a title.
			staging := peerStaging(settings.RootFolder{Path: dir}, item)
			name, folder, ok := stagedName(row.file)
			if !ok {
				t.Fatal("no name")
			}
			target := path.Join(staging, folder, name)
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if path.Ext(target) == ".cbz" {
				writePageArchive(t, target)
			} else if err := os.Truncate(target, 300<<20); err != nil {
				t.Fatal(err)
			}

			payload, err := json.Marshal(importjob.Payload{SourcePath: staging, Origin: library.ImportOriginPeer, CategoryID: &category.ID, ItemID: &item})
			if err != nil {
				t.Fatal(err)
			}
			// A file on its way for the item, which the import's end settles without waiting for the sweep.
			peers := library.NewPeers(p.library)
			if err := peers.Want(ctx, item, 3, []library.PeerFile{{MediaObjectID: 1, FileKey: library.FileKey{SizeBytes: 1, QuickHash: "q"}, RelPath: row.file}}, 1); err != nil {
				t.Fatal(err)
			}
			fetches, err := peers.Fetches(ctx, item)
			if err != nil || len(fetches) != 1 {
				t.Fatal(fetches, err)
			}
			if err := peers.SetFetch(ctx, fetches[0].ID, library.PeerFetchImporting, false, "", 2); err != nil {
				t.Fatal(err)
			}
			if err := p.settlingPeerFiles(importjob.NewJob(p.importConfig())).Run(ctx, jobs.Job{Type: importjob.JobType, Payload: payload}); err != nil {
				t.Fatal(err)
			}
			if fetches, err = peers.Fetches(ctx, item); err != nil || fetches[0].State != library.PeerFetchDone {
				t.Errorf("fetch after the import ended: %+v %v", fetches, err)
			}
			if _, err := os.Stat(staging); !os.IsNotExist(err) {
				t.Errorf("the staging folder stays: %v", err)
			}
			var workID, placed int64
			var reason string
			if err := p.library.Read().QueryRowContext(ctx, `SELECT work_id FROM desired_item WHERE id = ?`, item).Scan(&workID); err != nil {
				t.Fatal(err)
			}
			rows := p.library.Read().QueryRowContext(ctx, `SELECT COALESCE(u.work_id, 0), u.decision || ' ' || COALESCE(u.reason, '') FROM import_unit u
				JOIN import_session s ON s.id = u.session_id WHERE s.source_path = ? ORDER BY u.id LIMIT 1`, staging)
			if err := rows.Scan(&placed, &reason); err != nil {
				t.Fatal(err)
			}
			if placed != workID || reason != "COMMIT " {
				t.Errorf("work %d, %q; want the item's work %d committed", placed, reason, workID)
			}
		})
	}
}

// writePageArchive writes a comic archive holding one page.
func writePageArchive(t *testing.T, target string) {
	t.Helper()
	file, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	page, err := archive.Create("001.png")
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(page, image.NewGray(image.Rect(0, 0, 600, 900))); err != nil {
		t.Fatal(err)
	}
	// Stored, not compressed, so the archive is over the size a stub is under.
	padding, err := archive.CreateHeader(&zip.FileHeader{Name: "002.png", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := padding.Write(make([]byte, 60<<20)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(archive.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
}
