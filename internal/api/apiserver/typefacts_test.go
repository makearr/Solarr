package apiserver_test

import (
	"slices"

	"github.com/makearr/Solarr/internal/db/settings"
)

// The tests stand in for the media registry, which registers these at start-up.
func init() {
	audio := append(slices.Clone(settings.DefaultAudiobookSources), settings.SourceMusicBrainz)
	settings.SetTypeFacts(map[string]settings.TypeFacts{
		"tv":    {Providers: []string{settings.SourceWikidata, settings.TVSourceSkyhook, settings.TVSourceTMDB, settings.TVSourceTVDB, settings.TVSourceTVmaze, settings.TVSourceAniList, settings.TVSourceKitsu, settings.TVSourceMAL, settings.TVSourceAniDB, settings.MovieSourceIMDb, settings.MovieSourceOMDb, settings.MovieSourceFanart, settings.LocalSource("jellyfin"), settings.LocalSource("emby")}, ExtraProviders: []string{settings.SourceAnimeIDs, settings.SourceTheXEM}, TargetFamily: "video", MetadataSources: settings.DefaultSeriesSources, KindMetadataSources: map[string][]string{"anime": settings.DefaultAnimeSources}},
		"movie": {Providers: []string{settings.SourceWikidata, settings.TVSourceTMDB, settings.TVSourceTVDB, settings.MovieSourceRadarr, settings.MovieSourceMDBList, settings.MovieSourceIMDb, settings.MovieSourceOMDb, settings.MovieSourceFanart, settings.LocalSource("jellyfin"), settings.LocalSource("emby")}, TargetFamily: "video", MetadataSources: settings.DefaultMovieSources},
		"adult": {Providers: []string{settings.SourceWikidata, settings.AdultSourceWhisparr, settings.AdultSourceStashDB, settings.AdultSourceThePornDB, settings.AdultSourceFansDB, settings.LocalSource("stash")}, TargetFamily: "video", MetadataSources: settings.DefaultAdultSources, NoStartingLanguages: true},
		"book":  {Providers: []string{settings.SourceWikidata, settings.BookSourceOpenLibrary, settings.BookSourceGoogleBooks, settings.BookSourceHardcover, settings.BookSourceArchive, settings.BookSourceFantLab, settings.BookSourceBookBrainz, settings.LocalSource("audiobookshelf"), settings.LocalSource("kavita"), settings.LocalSource("calibre")}, TargetFamily: "book", MetadataSources: settings.DefaultBookSources},
		"comic": {Providers: []string{settings.SourceWikidata, settings.TVSourceAniList, settings.ComicSourceComicVine, settings.ComicSourceMetron, settings.ComicSourceGCD, settings.ComicSourceMangaUpdates, settings.ComicSourceMangaDex, settings.LocalSource("kavita")},
			TargetFamily: "book", PageArchives: true, TargetLabel: "Comic default", KindTargetLabels: map[string]string{"manga": "Manga default"},
			MetadataSources: settings.DefaultComicSources, KindMetadataSources: map[string][]string{"manga": settings.DefaultMangaSources},
		},
		"audiobook": {Providers: []string{settings.SourceWikidata, settings.SourceMusicBrainz, settings.BookSourceOpenLibrary, settings.BookSourceGoogleBooks, settings.BookSourceAudible, settings.BookSourceHardcover, settings.BookSourceITunes, settings.BookSourceFantLab, settings.LocalSource("audiobookshelf")}, TargetFamily: "spoken", MetadataSources: settings.DefaultAudiobookSources, KindMetadataSources: map[string][]string{"audio_drama": audio}},
		"music": {Providers: []string{settings.SourceWikidata, settings.SourceBrainzMash, settings.SourceLidarrProxy, settings.SourceMusicBrainz, settings.LocalSource("jellyfin"), settings.LocalSource("emby"), settings.LocalSource("navidrome")}, ExtraProviders: []string{settings.MovieSourceFanart, settings.SourceTheAudioDB, settings.SourceCoverArtArchive, settings.SourceListenBrainz, settings.SourceDeezer, settings.SourceITunesMusic, settings.SourceLastFM, settings.SourceDiscogs, settings.SourceSpotify, settings.SourceAcoustID},
			VideoKinds: []string{"concert_videos", "music_videos"}, NoStartingLanguages: true, MetadataSources: append([]string{settings.SourceWikidata}, settings.DefaultMetadataSourceOrder...),
		},
	})
}
