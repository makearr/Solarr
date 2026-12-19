package apiserver_test

import "github.com/makearr/Solarr/internal/db/settings"

// The tests stand in for the media registry, which registers these at start-up.
func init() {
	settings.SetTargetFamilies(map[string]string{"tv": "video", "movie": "video", "adult": "video", "book": "book", "comic": "book", "audiobook": "spoken"})
	settings.SetVideoKinds(map[string][]string{"music": {"concert_videos", "music_videos"}})
}
