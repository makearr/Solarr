package app

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/deezer"
	"github.com/makearr/Solarr/internal/metadata/discogs"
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
	catalogue music.Catalogues
	people    library.People
	lists     library.ListAliases
}

// Search is MusicBrainz's search widened by the alias lists.
func (l albumLookup) Search(ctx context.Context, priority musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return music.SearchListed(ctx, l.lists, artist, title, func(ctx context.Context, artist, title string) ([]musicbrainz.ReleaseGroupMatch, error) {
		return l.Provider.Search(ctx, priority, artist, title, limit)
	})
}

// Album answers a release of the other catalogue there, and any other at MusicBrainz.
func (l albumLookup) Album(ctx context.Context, priority musicbrainz.Priority, group, release string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	if music.IsCatalogueID(group) {
		return l.catalogue.Album(ctx, group)
	}
	return l.Provider.Album(ctx, priority, group, release)
}

// Releases is Album for a group's releases: the other catalogue's album is its own one release.
func (l albumLookup) Releases(ctx context.Context, priority musicbrainz.Priority, group string) ([]musicbrainz.Release, error) {
	if music.IsCatalogueID(group) {
		_, release, err := l.catalogue.Album(ctx, group)
		return []musicbrainz.Release{release}, err
	}
	return l.Provider.Releases(ctx, priority, group)
}

// CatalogueAlbums are the held releases of an artist that MusicBrainz lacks.
func (l albumLookup) CatalogueAlbums(ctx context.Context, artist string) []string {
	// Switched off, a held release is not asked after, so recalling it would only report a failed lookup.
	if !l.catalogueOn() {
		return nil
	}
	ids, err := l.people.CatalogueAlbumsByArtist(ctx, artist)
	if err != nil {
		l.logger.WarnContext(ctx, "catalogue albums not read", slog.Any("error", err))
	}
	return ids
}

func (l albumLookup) catalogueOn() bool { return l.catalogue.On() }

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
		catalogue: p.musicCatalogue(),
		people:    library.NewPeople(p.library),
		lists:     library.NewListAliases(p.library),
	}
}

// musicCatalogue is every release catalogue beside MusicBrainz: Deezer needs no key, Discogs the owner's token.
func (p *process) musicCatalogue() music.Catalogues {
	dc := discogs.New(p.providerClient(providerDiscogs, nil, httpx.ClientConfig{}), p.providerKey(settings.SourceDiscogs))
	return music.Catalogues{
		{
			Name: settings.SourceDeezer, Source: deezer.New(p.providerClient(providerDeezer, nil, httpx.ClientConfig{})),
			On: func() bool { return p.cache.Snapshot().ProviderEnabled(settings.SourceDeezer) },
		},
		{
			Name: settings.SourceDiscogs, Source: dc,
			On: func() bool { return p.cache.Snapshot().ProviderEnabled(settings.SourceDiscogs) && dc.Configured() },
		},
	}
}
