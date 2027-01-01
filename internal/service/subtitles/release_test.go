package subtitles

import (
	"testing"

	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
)

func TestReleaseLikenessCountsSourceFamiliesCutsAndSisterGroups(t *testing.T) {
	for _, c := range []struct {
		name, file, release string
		hash                bool
		want                int
	}{
		{"a web rip fits a web download", "Invented.Film.2010.1080p.WEB-DL.x264-GRP.mkv", "Invented.Film.2010.1080p.WEBRip.x264-GRP", false, 60},
		{"a disc encode fits a disc", "Invented.Film.2010.1080p.BluRay.x264-GRP.mkv", "Invented.Film.2010.1080p.BDRip.x264-GRP", false, 60},
		{"sister groups count as one", "Invented.Film.2010.1080p.BluRay.x264-DIMENSION.mkv", "Invented.Film.2010.1080p.BluRay.x264-LOL", false, 60},
		{"another cut loses", "Invented.Film.2010.1080p.BluRay.x264-GRP.mkv", "Invented.Film.2010.Extended.Cut.1080p.BluRay.x264-GRP", false, 30},
		{"the same cut does not", "Invented.Film.2010.EXTENDED.1080p.BluRay.x264-GRP.mkv", "Invented.Film.2010.Extended.1080p.BluRay.x264-GRP", false, 60},
		{"a hash against the stated source is not believed", "Invented.Film.2010.1080p.BluRay.x264-GRP.mkv", "Invented.Film.2010.1080p.WEB-DL.x264-GRP", true, 48},
	} {
		candidate := subtitleprovider.Candidate{Language: "en", Release: c.release, HashMatch: c.hash}
		if got := Score(Target{FileName: c.file, Language: "en"}, candidate); got.Score != c.want {
			t.Errorf("%s: score %d (%+v), want %d", c.name, got.Score, got.Components, c.want)
		}
	}
}
