package music

import (
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// Albums of one name are told apart by their date, and Review's compact form keeps both the title and it.
func TestAlbumCandidates_CarryTitleAndYearIntoReview(t *testing.T) {
	got := AlbumCandidates(AlbumDecision{Scores: []ReleaseScore{
		{Candidate: AlbumCandidate{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "a", Title: "Invented", FirstReleaseDate: "1984"}}},
	}})
	stored, err := library.UnitCandidates(library.CandidatesJSON(got))
	if err != nil || len(stored) != 1 || stored[0].Dated() != "1984" {
		t.Fatalf("candidates = %+v, %v", stored, err)
	}
	if want := `"title":"Invented","date":"1984"`; !strings.Contains(library.CandidatesJSON(got), want) {
		t.Errorf("stored = %s, want %s", library.CandidatesJSON(got), want)
	}
}
