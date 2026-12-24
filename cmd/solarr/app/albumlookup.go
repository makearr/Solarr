package app

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/metadata/spotify"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// albumLookup is what album matching asks: MusicBrainz, and Spotify for the links some files carry in their tags.
type albumLookup struct {
	musicbrainz.Provider
	spotify.Client
	spotifyOn func() bool
	logger    *slog.Logger
}

// ExactIDFailed reports a folder's ids that could not be resolved, which only narrows what is recalled.
func (l albumLookup) ExactIDFailed(ctx context.Context, err error) {
	l.logger.WarnContext(ctx, "album ids not looked up", slog.Any("error", err))
}

// Configured says Spotify may be asked: switched on and with the owner's own credential.
func (l albumLookup) Configured() bool { return l.spotifyOn() && l.Client.Configured() }

func (p *process) albumLookup() albumLookup {
	return albumLookup{
		Provider:  p.musicBrainzProvider(),
		Client:    spotify.New(p.providerClient(providerSpotify, nil, httpx.ClientConfig{}), p.providerKey(settings.SourceSpotify), clock.NewSystem().Now),
		spotifyOn: func() bool { return p.cache.Snapshot().ProviderEnabled(settings.SourceSpotify) },
		logger:    p.logger,
	}
}
