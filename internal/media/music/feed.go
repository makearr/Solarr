package music

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/rss"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parse"
)

// feedAudioCategory is Newznab's Audio, for an indexer with no categories set: without one a feed is mostly
// television (2026-09-30).
const feedAudioCategory = 3000

// feedAlbumsPerArtist bounds the wanted albums one release artist is judged against.
const feedAlbumsPerArtist = 200

// Feed is music's part of the RSS sync: a feed's releases are offered to the wanted albums of the artist they name. Every field but Logger is required.
type Feed struct {
	Grab     Grab
	Indexers IndexerSource
	// Wanted answers the albums a release could still satisfy or better.
	Wanted func(context.Context) ([]library.WantedAlbum, error)
	Logger *slog.Logger
}

// FeedIndexers implements rss.Feed.
func (f Feed) FeedIndexers(ctx context.Context) ([]judge.Conn, error) { return f.Indexers(ctx) }

// FeedRequest implements rss.Feed.
func (Feed) FeedRequest() indexer.SearchRequest {
	return indexer.SearchRequest{Function: musicFunction, Categories: []int{feedAudioCategory}}
}

// OfferFeed implements rss.Feed.
func (f Feed) OfferFeed(ctx context.Context, conn judge.Conn, raws []indexer.RawItem, at time.Time) rss.Tally {
	var tally rss.Tally
	wanted, err := f.Wanted(ctx)
	if err != nil {
		f.logger().Warn("rss sync: wanted albums", "error", err)
		return tally
	}
	byKey := map[string][]int64{}
	for _, album := range wanted {
		for _, key := range artistKeys(album.Artists...) {
			byKey[key] = append(byKey[key], album.ItemID)
		}
	}
	offered := map[int64][]indexer.RawItem{}
	for _, raw := range raws {
		matched := map[int64]bool{}
		for _, key := range artistKeys(parse.Parse(raw.Title).Identity.Artist) {
			for _, itemID := range byKey[key][:min(len(byKey[key]), feedAlbumsPerArtist)] {
				if !matched[itemID] {
					matched[itemID] = true
					offered[itemID] = append(offered[itemID], raw)
				}
			}
		}
	}
	for _, itemID := range slices.Sorted(maps.Keys(offered)) {
		if ctx.Err() != nil {
			return tally
		}
		f.offer(ctx, conn, itemID, offered[itemID], at, &tally)
	}
	return tally
}

// artistKeys are the names and each name credited within them as a feed may spell them: without case, punctuation,
// spaces or a leading "The", umlauts both spelt out and dropped. Judging the release compares the names in full.
func artistKeys(names ...string) []string {
	var keys []string
	add := func(name string) {
		cleaned := withoutLeadingThe(cleanSearchText(name))
		for _, spelling := range []string{withoutAccents(germanSpelling(cleaned)), withoutAccents(cleaned)} {
			key := strings.ToLower(strings.ReplaceAll(spelling, " ", ""))
			if key == "" {
				key = strings.ToLower(strings.TrimSpace(name))
			}
			if key != "" && !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	for _, name := range names {
		add(name)
		for _, credited := range splitArtists(name) {
			add(credited)
			if leader, _, found := strings.Cut(credited, " and the "); found {
				add(leader)
			}
		}
	}
	return keys
}

func (f Feed) offer(ctx context.Context, conn judge.Conn, itemID int64, raws []indexer.RawItem, at time.Time, tally *rss.Tally) {
	result, err := f.Grab.JudgeFeedAndSend(ctx, itemID, conn, raws, at)
	switch {
	case errors.Is(err, ErrTrackSearchNotSupported), result.AlreadyInFlight:
		return
	case err != nil:
		f.logger().Warn("rss sync: judging failed", "item_id", itemID, "error", err)
		return
	}
	tally.Judged++
	if result.Sent != nil {
		tally.Sent++
		f.logger().Info("rss sync: release sent", "item_id", itemID, "release", result.Sent.CandidateTitle)
	}
	if result.Held {
		tally.Held++
	}
	if len(result.Refusals) > 0 {
		f.logger().Info("rss sync: releases refused", "item_id", itemID, "refused", result.Refusals)
	}
}

func (f Feed) logger() *slog.Logger {
	if f.Logger == nil {
		return slog.Default()
	}
	return f.Logger
}
