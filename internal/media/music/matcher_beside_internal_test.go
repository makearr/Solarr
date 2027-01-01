package music

import (
	"log/slog"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

func TestBesideAlbums_TheArtistOfTheAlbumsBesideIt(t *testing.T) {
	unit := func(relPath string) inspect.Unit { return inspect.Unit{Media: []inspect.File{{RelPath: relPath}}} }
	group := func(id, artist string) model.Identification {
		return model.Identification{
			ExternalID: &model.ExternalID{Provider: ProviderReleaseGroup, ExternalID: id}, Confidence: 0.85,
			Evidence: []model.MatchEvidence{{Kind: EvidenceArtist, Detail: artist}},
		}
	}
	on := func(provider string) batch.FileMatch {
		return batch.FileMatch{Work: &batch.FileWork{External: model.ExternalID{Provider: provider, ExternalID: "w"}}}
	}
	held := func(relPath string) batch.UnitMatch {
		return batch.UnitMatch{
			Candidates: []model.Identification{group("theirs", "Other Band"), group("ours", "Invented Band")}, Confidence: 0.85,
			Files: map[string]batch.FileMatch{relPath: {Unplaced: true}},
		}
	}
	request := batch.MatchRequest{
		Units: []inspect.Unit{unit("Band/One/a.flac"), unit("Band/Two/b.flac"), unit("Loose/c.flac")},
		Scanned: map[string]batch.ScannedFile{
			"Band/One/a.flac": {Probe: mediatool.Probe{Tags: mediatool.Tags{"albumartist": "INVENTED BAND"}}},
		},
	}
	matches := []batch.UnitMatch{
		{Files: map[string]batch.FileMatch{"Band/One/a.flac": on(ProviderReleaseGroup)}}, held("Band/Two/b.flac"), held("Loose/c.flac"),
	}

	got := besideAlbums(request, matches, 0.9)

	if len(got) != 1 || got[1].ExternalID != "ours" {
		t.Errorf("tipped = %+v, want the second folder on its artist's group, the loose one left", got)
	}
	// A folder with a file already placed is not moved.
	matches[1].Files["Band/Two/other.flac"] = on(ProviderReleaseGroup)
	if got := besideAlbums(request, matches, 0.9); len(got) != 0 {
		t.Errorf("a partly placed folder was tipped: %+v", got)
	}
	delete(matches[1].Files, "Band/Two/other.flac")
	// A folder's own unverified work names nobody.
	matches[0].Files["Band/One/a.flac"] = on(model.LocalProviderPrefix + "music")
	if got := besideAlbums(request, matches, 0.9); len(got) != 0 {
		t.Errorf("an unverified neighbour supported: %+v", got)
	}
}

func TestMatchInPlace_TheGroupBesideTakesTheFiles(t *testing.T) {
	m := NewMatcher(MatcherConfig{Logger: slog.New(slog.DiscardHandler)})
	out := m.matchInPlace(t.Context(), inPlaceRequest{
		observed:       []scan.Observed{{File: scan.Found{RelPath: "Band/Two/01 Song.flac"}, Probe: mediatool.Probe{Path: "Band/Two/01 Song.flac", Tags: mediatool.Tags{"title": "Song"}}}},
		mediaObjectIDs: []int64{0},
		beside:         &model.ExternalID{Provider: ProviderReleaseGroup, ExternalID: "ours", Confidence: 0.93},
	}).unitMatch()

	file := out.Files["Band/Two/01 Song.flac"]
	if !placedOnAWork(file) || file.Work.External.ExternalID != "ours" || len(file.Passes) != 2 || file.Passes[1].Pass != PassBeside {
		t.Errorf("file = %+v", file)
	}
}
