package app

import (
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
}

// Configured says Spotify may be asked: switched on and with the owner's own credential.
func (l albumLookup) Configured() bool { return l.spotifyOn() && l.Client.Configured() }

func (p *process) albumLookup() albumLookup {
	return albumLookup{
		Provider:  p.musicBrainzProvider(),
		Client:    spotify.New(p.providerClient(providerSpotify, nil, httpx.ClientConfig{}), p.providerKey(settings.SourceSpotify), clock.NewSystem().Now),
		spotifyOn: func() bool { return p.cache.Snapshot().ProviderEnabled(settings.SourceSpotify) },
	}
}
