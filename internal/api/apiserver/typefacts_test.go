package apiserver_test

import "github.com/makearr/Solarr/internal/db/settings"

// The tests stand in for the media registry, which registers these at start-up.
func init() {
	settings.SetTypeFacts(map[string]settings.TypeFacts{
		"tv": {TargetFamily: "video"}, "movie": {TargetFamily: "video"}, "adult": {TargetFamily: "video"}, "book": {TargetFamily: "book"},
		"comic":     {TargetFamily: "book", PageArchives: true, TargetLabel: "Comic default", KindTargetLabels: map[string]string{"manga": "Manga default"}},
		"audiobook": {TargetFamily: "spoken"}, "music": {VideoKinds: []string{"concert_videos", "music_videos"}},
	})
}
