package tv

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/skyhook"
)

type oneShowSkyhook struct{ show skyhook.Series }

func (s oneShowSkyhook) Series(context.Context, int64) (skyhook.Series, error)    { return s.show, nil }
func (s oneShowSkyhook) Search(context.Context, string) ([]skyhook.Series, error) { return nil, nil }

// TMDB lists a second series of the title that TheTVDB does not: enough files that fit settle it, a few do not.
func TestByEpisodes_ANamesakeOnlyTMDBListsLeavesEnoughFittingFilesToSettle(t *testing.T) {
	show := skyhook.Series{TVDBID: 1, Title: "Example Show"}
	for number := 1; number <= 12; number++ {
		show.Episodes = append(show.Episodes, skyhook.Episode{SeasonNumber: 1, EpisodeNumber: number})
	}
	resolver := Resolver{Service: Service{Skyhook: oneShowSkyhook{show}}}
	listed := Candidate{TVDBID: 1, Title: "Example Show"}
	for _, want := range []struct {
		files  int
		rival  Candidate
		picked bool
	}{
		{episodesToTrustTheNumbers, Candidate{TMDBID: 9, Title: "Example Show"}, true},
		{episodesToTrustTheNumbers - 1, Candidate{TMDBID: 9, Title: "Example Show"}, false},
		{episodesToTrustTheNumbers, Candidate{TMDBID: 9, Title: "Example Show Reunion"}, false},
	} {
		var files []string
		for number := 1; number <= want.files; number++ {
			files = append(files, fmt.Sprintf("Example Show/Season 1/Example Show - S01E%02d.mkv", number))
		}
		pick, ok := resolver.byEpisodes(t.Context(), []Candidate{listed, want.rival}, files, time.Unix(0, 0))
		if ok != want.picked || ok && pick.TVDBID != 1 {
			t.Errorf("%d files against %q: picked %v %d, want %v", want.files, want.rival.Title, ok, pick.TVDBID, want.picked)
		}
	}
}
