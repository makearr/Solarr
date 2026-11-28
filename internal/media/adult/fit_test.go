package adult

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

func TestImporter_Fit(t *testing.T) {
	importer := NewImporter(ImporterConfig{})
	for name, tc := range map[string]struct {
		file string
		want float64
	}{
		"a release saying XXX": {"Studio.20.05.14.Title.XXX.1080p.mp4", batch.FitDecisive},
		"a scene named by day": {"[Studio] Title (2020-05-14).mp4", batch.FitCertain},
		"a film named by year": {"Film (2001).mkv", 0},
		"sound":                {"01.flac", 0},
	} {
		if got := importer.Fit(inspect.Unit{Media: []inspect.File{{RelPath: tc.file, SizeBytes: 900}}}); got != tc.want {
			t.Errorf("%s: fit %v, want %v", name, got, tc.want)
		}
	}
}

// "HD" is a quality tag in most names and part of the title in some: the title as written still names the scene.
func TestPickCandidate_AWordTheParserTakesForQualityMayBeTheTitles(t *testing.T) {
	info, ok := parseadult.ParsePath("Some Studio/Mara HD #003 Part A (2008-02-12)/[Some Studio] Mara HD #003 Part A (2008-02-12) - Mara.mp4")
	if !ok || info.Title == info.Raw {
		t.Fatalf("parsed %+v, want the quality word taken out of the title", info)
	}
	listed := []Candidate{{Title: "Mara HD #003 Part A", Date: "2008-02-12"}, {Title: "Mara HD #003 Part B", Date: "2008-02-12", Rank: 1}}
	pick, confidence, picked := pickCandidate(listed, info)
	if !picked || pick.Title != "Mara HD #003 Part A" || confidence != model.FolderExactMatch {
		t.Errorf("picked %v %q %v, want part A", picked, pick.Title, confidence)
	}
}

// A file name cannot hold the colon of "2:14h" and drops it without a space.
func TestPickCandidate_ANumbersColonIsDroppedFromTheFileName(t *testing.T) {
	info := parseadult.Info{Title: "Mara - Night Shift 214h of it", Date: "2024-03-20"}
	listed := []Candidate{{Title: "Mara - Night Shift 2:14h of it", Date: "2024-03-20"}, {Title: "Mara - Night Shift 2:26h of it", Date: "2024-03-20", Rank: 1}}
	pick, confidence, picked := pickCandidate(listed, info)
	if !picked || pick.Title != listed[0].Title || confidence != model.FolderExactMatch {
		t.Errorf("picked %v %q %v, want the 2:14h one", picked, pick.Title, confidence)
	}
}
