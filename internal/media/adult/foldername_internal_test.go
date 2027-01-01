package adult

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

func TestADownloadsSortingFolderIsNeverSearched(t *testing.T) {
	for source, asked := range map[string]bool{"/downloads/a": false, "/downloads/Saltwind Atlas": true} {
		server := &fakeServer{}
		Matcher{Resolver: Resolver{Service: newFilmService(t, server)}}.MatchUnits(t.Context(), batch.MatchRequest{
			CategoryID: 3, SourcePath: source, NamesOnly: true,
			Units: []inspect.Unit{{Media: []inspect.File{{RelPath: "Zorblat.Quest.1080p.mp4"}}}},
		})
		folder := "search:" + source[len("/downloads/"):]
		if got := slices.Contains(server.asked, folder); got != asked {
			t.Errorf("%s: asked %q, want the folder asked = %t", source, server.asked, asked)
		}
	}
}
