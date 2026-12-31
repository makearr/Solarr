package music

import (
	"context"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// termChoices are the words a person may search an album with instead of its own.
var termChoices = []media.Choice{{Key: "artist", Label: "Artist"}, {Key: "album", Label: "Album"}}

// Searching is music's part of a search a person asks for: always a whole album, as in Lidarr.
type Searching struct {
	Acquire  Grab
	Indexers IndexerSource
	Clock    clock.Clock
}

// SearchWanted implements media.Searching.
func (s Searching) SearchWanted(ctx context.Context, search media.WantedSearch) (judge.Result, error) {
	conns, now, err := s.prepare(ctx, search, media.SearchConns)
	if err != nil {
		return judge.Result{}, err
	}
	var custom *SearchTerms
	if artist, album := search.Terms["artist"], search.Terms["album"]; artist != "" || album != "" {
		if artist == "" || album == "" {
			return judge.Result{}, fmt.Errorf("%w: different terms need both an artist and an album", media.ErrInvalidTerms)
		}
		custom = &SearchTerms{Artist: artist, Album: album}
	}
	return s.Acquire.Search.SearchItemWithTerms(judge.AskedFor(ctx), search.ItemID, conns, now, custom)
}

// GrabWanted implements media.Searching.
func (s Searching) GrabWanted(ctx context.Context, search media.WantedSearch) (judge.Result, dispatch.Best, error) {
	conns, now, err := s.prepare(ctx, search, media.GrabConns)
	if err != nil {
		return judge.Result{}, dispatch.Best{}, err
	}
	result, err := s.Acquire.SearchAndSend(judge.AskedFor(ctx), search.ItemID, conns, dispatch.GrabUser, now)
	if err == nil {
		err = media.GrabRefusal(conns, result.Best)
	}
	return result.Search, result.Best, err
}

func (s Searching) prepare(ctx context.Context, search media.WantedSearch, indexers media.ConnsFor) ([]judge.Conn, time.Time, error) {
	if search.Part != "" {
		return nil, time.Time{}, media.ErrWholeItemOnly
	}
	conns, err := indexers(ctx, "music", s.Indexers)
	return conns, s.Clock.Now(), err
}
