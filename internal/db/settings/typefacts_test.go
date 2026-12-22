package settings

import "testing"

// The tests stand in for the media registry, which registers these at start-up.
func init() {
	SetTypeFacts(map[string]TypeFacts{
		"tv": {TargetFamily: "video"}, "movie": {TargetFamily: "video"}, "adult": {TargetFamily: "video"}, "book": {TargetFamily: "book"},
		"comic":     {TargetFamily: "book", PageArchives: true, TargetLabel: "Comic default", KindTargetLabels: map[string]string{"manga": "Manga default"}},
		"audiobook": {TargetFamily: "spoken"}, "music": {VideoKinds: []string{"concert_videos", "music_videos"}},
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
