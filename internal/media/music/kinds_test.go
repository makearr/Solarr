package music

import "testing"

func TestLibraryKinds_VideoKindsCountVideosNotAlbums(t *testing.T) {
	for _, kind := range libraryKinds {
		video := kind.Key == "concert_videos" || kind.Key == "music_videos"
		if video && kind.Work.Many != "Videos" {
			t.Errorf("%s names its works %q, want Videos", kind.Key, kind.Work.Many)
		}
		if !video && kind.Work.Many != "" {
			t.Errorf("%s overrides the type's work noun with %q", kind.Key, kind.Work.Many)
		}
	}
}
