package adapters

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// lidarrArtistsTTL is how long an instance's artist list is reused, so a sweep over many follows reads it once.
const lidarrArtistsTTL = 10 * time.Minute

// LidarrListing answers the albums the connected Lidarr instances list for an artist, so a follow never brings in fewer than they hold.
type LidarrListing struct {
	Cache  *settings.Cache
	Lidarr LidarrClientFactory
	Clock  clock.Clock
	Logger *slog.Logger

	mu      sync.Mutex
	artists map[int64]cachedArtists
}

type cachedArtists struct {
	at      time.Time
	byMBID  map[string]arrimport.LidarrArtist
	baseURL string
}

// AlbumsOf lists what every enabled Lidarr connection of the library (or of none) holds for the artist; an unreachable instance adds nothing.
func (l *LidarrListing) AlbumsOf(ctx context.Context, categoryID int64, artistMBID string) ([]arrimport.LidarrAlbum, error) {
	instances, err := l.Cache.ArrInstances(ctx)
	if err != nil {
		return nil, err
	}
	var listed []arrimport.LidarrAlbum
	for _, instance := range instances {
		if instance.App != settings.ArrAppLidarr || !instance.Enabled || (instance.CategoryID != nil && *instance.CategoryID != categoryID) {
			continue
		}
		albums, err := l.albumsFrom(ctx, instance, artistMBID)
		if err != nil {
			l.logger().WarnContext(ctx, "lidarr album listing skipped", slog.Int64("instance_id", instance.ID), slog.Any("error", err))
			continue
		}
		listed = append(listed, albums...)
	}
	return listed, nil
}

func (l *LidarrListing) albumsFrom(ctx context.Context, instance settings.ArrInstance, artistMBID string) ([]arrimport.LidarrAlbum, error) {
	apiKey, err := l.Cache.DecryptedAPIKey(ctx, instance.ID)
	if err != nil {
		return nil, err
	}
	client := l.Lidarr(instance.BaseURL, apiKey.Reveal())
	artists, err := l.artistsOf(ctx, instance, client)
	if err != nil {
		return nil, err
	}
	artist, found := artists[artistMBID]
	if !found {
		return nil, nil
	}
	return client.Albums(ctx, artist.ID)
}

func (l *LidarrListing) artistsOf(ctx context.Context, instance settings.ArrInstance, client arrimport.LidarrClient) (map[string]arrimport.LidarrArtist, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cached, ok := l.artists[instance.ID]; ok && cached.baseURL == instance.BaseURL && l.Clock.Since(cached.at) < lidarrArtistsTTL {
		return cached.byMBID, nil
	}
	all, err := client.Artists(ctx)
	if err != nil {
		return nil, err
	}
	byMBID := make(map[string]arrimport.LidarrArtist, len(all))
	for _, artist := range all {
		byMBID[artist.ForeignArtistID] = artist
	}
	if l.artists == nil {
		l.artists = map[int64]cachedArtists{}
	}
	l.artists[instance.ID] = cachedArtists{at: l.Clock.Now(), byMBID: byMBID, baseURL: instance.BaseURL}
	return byMBID, nil
}

func (l *LidarrListing) logger() *slog.Logger {
	if l.Logger == nil {
		return slog.Default()
	}
	return l.Logger
}
