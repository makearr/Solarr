package settings

import (
	"slices"
	"testing"
)

// The tests stand in for the media registry, which registers these at start-up.
func init() {
	audio := append(slices.Clone(DefaultAudiobookSources), SourceMusicBrainz)
	SetTypeFacts(map[string]TypeFacts{
		"tv":    {TargetFamily: "video", MetadataSources: DefaultSeriesSources, KindMetadataSources: map[string][]string{"anime": DefaultAnimeSources}},
		"movie": {TargetFamily: "video", MetadataSources: DefaultMovieSources},
		"adult": {TargetFamily: "video", MetadataSources: DefaultAdultSources, NoStartingLanguages: true},
		"book":  {TargetFamily: "book", MetadataSources: DefaultBookSources},
		"comic": {
			TargetFamily: "book", PageArchives: true, TargetLabel: "Comic default", KindTargetLabels: map[string]string{"manga": "Manga default"},
			MetadataSources: DefaultComicSources, KindMetadataSources: map[string][]string{"manga": DefaultMangaSources},
		},
		"audiobook": {TargetFamily: "spoken", MetadataSources: DefaultAudiobookSources, KindMetadataSources: map[string][]string{"audio_drama": audio}},
		"music": {
			VideoKinds: []string{"concert_videos", "music_videos"}, NoStartingLanguages: true, MetadataSources: append([]string{SourceWikidata}, DefaultMetadataSourceOrder...),
		},
	})
}

func TestPreferredTargetLabelFor(t *testing.T) {
	for _, c := range []struct{ mediaType, kind, want string }{
		{"comic", "comics", "Comic default"}, {"comic", "manga", "Manga default"}, {"tv", "anime", PreferredTargetLabel},
	} {
		if got := PreferredTargetLabelFor(c.mediaType, c.kind); got != c.want {
			t.Errorf("PreferredTargetLabelFor(%s, %s) = %q, want %q", c.mediaType, c.kind, got, c.want)
		}
	}
}

// A kind with an order of its own takes it, every other kind the type's.
func TestDefaultMetadataSourcesFollowsTheKind(t *testing.T) {
	for kind, want := range map[string][]string{"anime": DefaultAnimeSources, "series": DefaultSeriesSources, "": DefaultSeriesSources} {
		if got := DefaultMetadataSources("tv", kind); !slices.Equal(got, want) {
			t.Errorf("kind %q = %v, want %v", kind, got, want)
		}
	}
}
