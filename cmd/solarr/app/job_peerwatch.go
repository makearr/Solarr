package app

import (
	"context"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// peerWatch takes over what the other side's users played in one linked pair, for the users mapped to someone here.
type peerWatch struct {
	store     library.Peers
	play      library.Playback
	watched   func(ctx context.Context, since, after int64) (instancelink.WatchPage, error)
	users     []settings.PeerUser
	link      settings.PeerLibrary
	mediaType string
}

// Watch state of a peer is kept under its id negated, which no media server has.
func (w peerWatch) run(ctx context.Context) error {
	server, mark := -w.link.PeerID, "library "+strconv.FormatInt(w.link.PeerCategoryID, 10)
	userOf := map[int64]int64{}
	for _, user := range w.users {
		userOf[user.PeerUserID] = user.UserID
	}
	since, err := w.play.Since(ctx, server, mark)
	if err != nil {
		return err
	}
	newest, after := since, int64(0)
	for {
		page, err := w.watched(ctx, since, after)
		if err != nil {
			return err
		}
		var states []library.PlaybackState
		for _, row := range page.Rows {
			newest = max(newest, row.UpdatedAt)
			user := userOf[row.UserID]
			if user == 0 {
				continue
			}
			_, held, err := w.store.LocalWorks(ctx, w.mediaType, row.ExternalIDs, w.link.CategoryID)
			if err != nil {
				return err
			}
			if len(held) != 1 {
				continue
			}
			state := library.PlaybackState{ServerID: server, ServerUserID: strconv.FormatInt(user, 10), WorkID: held[0], Played: row.Played,
				PlayCount: row.PlayCount, PositionMS: row.PositionMS, DurationMS: row.DurationMS, LastPlayedAt: row.LastPlayedAt, UpdatedAt: row.UpdatedAt}
			if row.MediaRef != "" {
				part, found, err := w.store.PartByRef(ctx, held[0], row.MediaRef)
				if err != nil {
					return err
				}
				if !found {
					continue
				}
				state.PartID = part
			}
			states = append(states, state)
		}
		if err := w.play.Upsert(ctx, states); err != nil {
			return err
		}
		if page.Next <= after {
			break
		}
		after = page.Next
	}
	return w.play.SetSince(ctx, server, mark, newest)
}
