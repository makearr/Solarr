package apiserver_test

import (
	"slices"

	"github.com/makearr/Solarr/internal/db/settings"
)

// The tests stand in for the media registry, which registers these at start-up.
func init() {
	audio := append(slices.Clone(settings.DefaultAudiobookSources), settings.SourceMusicBrainz)
	settings.SetTypeFacts(map[string]settings.TypeFacts{
		"tv":    {TargetFamily: "video", MetadataSources: settings.DefaultSeriesSources, KindMetadataSources: map[string][]string{"anime": settings.DefaultAnimeSources}},
		"movie": {TargetFamily: "video", MetadataSources: settings.DefaultMovieSources},
		"adult": {TargetFamily: "video", MetadataSources: settings.DefaultAdultSources, NoStartingLanguages: true},
		"book":  {TargetFamily: "book", MetadataSources: settings.DefaultBookSources},
		"comic": {
			TargetFamily: "book", PageArchives: true, TargetLabel: "Comic default", KindTargetLabels: map[string]string{"manga": "Manga default"},
			MetadataSources: settings.DefaultComicSources, KindMetadataSources: map[string][]string{"manga": settings.DefaultMangaSources},
		},
		"audiobook": {TargetFamily: "spoken", MetadataSources: settings.DefaultAudiobookSources, KindMetadataSources: map[string][]string{"audio_drama": audio}},
		"music": {
			VideoKinds: []string{"concert_videos", "music_videos"}, NoStartingLanguages: true, MetadataSources: append([]string{settings.SourceWikidata}, settings.DefaultMetadataSourceOrder...),
		},
	})
}
