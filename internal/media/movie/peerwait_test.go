package movie_test

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/statistics/statisticstest"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/works"
)

// pairedInstance waits, or yields at the send.
type pairedInstance struct {
	wait, yield    bool
	asked, claimed int
}

func (p *pairedInstance) Ask(context.Context, int64, dispatch.GrabOrigin) (bool, error) {
	p.asked++
	return p.wait, nil
}

func (p *pairedInstance) Claim(context.Context, int64, []string) (func(), bool, error) {
	p.claimed++
	return func() {}, p.yield, nil
}

// An item another instance has or is getting is not sent here, whoever asked; a person's own grab never yields at the send.
func TestGrab_LeavesAnItemToAPairedInstance(t *testing.T) {
	for name, one := range map[string]struct {
		peer   pairedInstance
		origin dispatch.GrabOrigin
		sends  int
		asked  int
	}{
		"waits":                  {pairedInstance{wait: true}, dispatch.GrabRSS, 0, 1},
		"yields":                 {pairedInstance{yield: true}, dispatch.GrabRSS, 0, 1},
		"goes on":                {pairedInstance{}, dispatch.GrabRSS, 1, 1},
		"a person asks":          {pairedInstance{yield: true}, dispatch.GrabUser, 1, 1},
		"a person asks for held": {pairedInstance{wait: true}, dispatch.GrabUser, 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			cache := settingsCache(t)
			service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
			added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: movieProfile(t, cache, "Movie HD 1080p"), Monitor: movie.MonitorMovieOnly})
			if err != nil {
				t.Fatal(err)
			}
			pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie HD 1080p"))
			client := &sender{}
			search := movie.Search{
				Reader: library.NewSeriesReader(opened),
				Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
			}
			grab := movieGrab(t, opened, search, dispatch.DownloaderConn{ID: 5, Protocol: "usenet", Client: client})
			peer := one.peer
			grab.Automatic.Dispatch.Peers = &peer
			result, err := grab.Automatic.Run(t.Context(), added.ItemID, one.origin, atAddNow().Now(), func(ctx context.Context) ([]library.DecisionDetail, error) {
				found, err := search.JudgeFeed(ctx, added.ItemID, judge.Conn{ID: 1, Impl: "newznab"}, []indexer.RawItem{feedRaw("The.Example.Film.1999.1080p.BluRay.x264-GRP", "right")}, atAddNow().Now())
				return found.Decisions, err
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(client.requests) != one.sends || peer.asked != one.asked || result.PeerWait != (one.sends == 0) {
				t.Errorf("sends %d, asked %d, waiting %v", len(client.requests), peer.asked, result.PeerWait)
			}
		})
	}
}

// Without an indexer a person's grab still asks paired instances, and only then says that no indexer is there.
func TestGrabWanted_AsksPairedInstancesWithoutAnIndexer(t *testing.T) {
	for held, want := range map[bool]error{true: nil, false: media.ErrNoIndexers} {
		cache := settingsCache(t)
		service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
		added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: movieProfile(t, cache, "Movie HD 1080p"), Monitor: movie.MonitorMovieOnly})
		if err != nil {
			t.Fatal(err)
		}
		pinProfile(t, opened, added.WorkID, movieProfile(t, cache, "Movie HD 1080p"))
		search := movie.Search{
			Reader: library.NewSeriesReader(opened),
			Deps:   works.Deps{Desired: library.NewDesired(opened), Candidates: statistics.NewCandidates(statisticstest.Open(t)), Settings: cache, Clock: atAddNow()},
		}
		grab := movieGrab(t, opened, search)
		peer := pairedInstance{wait: held}
		grab.Automatic.Dispatch.Peers = &peer
		searching := movie.NewSearching(grab, func(context.Context) ([]judge.Conn, error) { return nil, nil }, atAddNow())
		_, best, err := searching.GrabWanted(t.Context(), media.WantedSearch{ItemID: added.ItemID})
		if !errors.Is(err, want) || best.PeerWait != held || peer.asked != 1 {
			t.Errorf("held there %v: waits %v, asked %d, %v", held, best.PeerWait, peer.asked, err)
		}
	}
}
