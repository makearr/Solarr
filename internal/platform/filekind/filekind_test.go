package filekind_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/platform/filekind"
)

func TestOf(t *testing.T) {
	for relPath, want := range map[string]filekind.Kind{
		"Artist/Album/01 - Song.FLAC":               filekind.Audio,
		"Author/Title/Title.M4B":                    filekind.Audio,
		"Show/Season 01/Show - S01E01.mkv":          filekind.Video,
		"Show/Season 01/Show - S01E01.en.srt":       filekind.Subtitle,
		"Artist/Album/cover.JPG":                    filekind.Image,
		"Artist/Album/album.cue":                    filekind.Other,
		"Show/Season 01/Show - S01E01.mkv.partial~": filekind.Other,
		"README": filekind.Other,
	} {
		if got := filekind.Of(relPath); got != want {
			t.Errorf("Of(%q) = %q, want %q", relPath, got, want)
		}
	}
}

func TestIsFeatureLeavesSamplesTrailersAndExtrasOut(t *testing.T) {
	for relPath, want := range map[string]bool{
		"Heat (1995)/Heat (1995).mkv":                                            true,
		"Show/Season 1/Show - S01E01.mp4":                                        true,
		"Heat (1995)/Extras/Making of.mkv":                                       false,
		"Heat (1995)/Trailers/trailer.mp4":                                       false,
		"Heat.1995.1080p/sample.mkv":                                             false,
		"Heat.1995.1080p/Heat-sample.mkv":                                        false,
		"Heat (1995)/Heat (1995).en.srt":                                         false,
		"Heat (1995)/cover.jpg":                                                  false,
		"Samplers (2001)/Samplers (2001).mkv":                                    true,
		"Studio/A Sample (2015-03-30)/[Studio] A Sample (2015-03-30) - Mara.mp4": true,
		"Free Sample (2012)/Free Sample (2012).mp4":                              true,
		"Heat (1995)/Heat (1995)-sample.mkv":                                     false,
		"Show/Season 1/Show - S01E34 - Sample.mp4":                               true,
		"Show/Season 6/Show - S06E04 - Sample Sale.mkv":                          true,
		"Show/Season 1/Show - S01E01-E02 - The Sample.mkv":                       true,
		"Show/Season 1/Show - S01E02 - Pilot-sample.mkv":                         false,
		"Show.S01E02.1080p.WEB-GRP/show.s01e02.web.sample.mkv":                   false,
	} {
		if got := filekind.IsFeature(relPath); got != want {
			t.Errorf("IsFeature(%q) = %v, want %v", relPath, got, want)
		}
	}
}
