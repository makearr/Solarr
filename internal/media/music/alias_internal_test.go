package music

import (
	"testing"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

func TestAlbumTitlePenalty_AnAliasOfTheGroupFits(t *testing.T) {
	candidate := AlbumCandidate{
		ReleaseGroup: musicbrainz.ReleaseGroup{Title: "Vitrum Portus", Aliases: []string{"Glass Harbour"}},
		Release:      musicbrainz.Release{Title: "Vitrum Portus"},
	}
	facts := folderFacts{albumTitles: []string{"Glass Harbour"}}
	if got := albumTitlePenalty(facts, candidate); got != 0 {
		t.Errorf("penalty = %v, want none", got)
	}
}
