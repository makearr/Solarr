package movie

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsemovie"
)

func TestFolderMayName(t *testing.T) {
	for rel, want := range map[string]bool{
		"a/Zorblat.Quest.2021.1080p.WEB-DL.H264-GRPX.mkv":       false,
		"downloads/Zorblat.Quest.2021.1080p.WEB-DL.mkv":         false,
		"Some Other Words/Zorblat.Quest.2021.1080p.WEB-DL.mkv":  false,
		"Zorblat Quest (2018)/Zorblat.Quest.2021.1080p.WEB.mkv": true,
		"Zorblat Quest/x7f3k.mkv":                               true,
		"Up (2009)/x7f3k.1999.mkv":                              true,
		"ab/x7f3k.mkv":                                          false,
	} {
		file, _ := parsemovie.ParsePathAt(rel, 2027)
		folder, _ := parsemovie.ParseFolderAt(rel, 2027)
		if got := folderMayName(folder, file); got != want {
			t.Errorf("%s: folder %+v may name %+v = %t", rel, folder.Title, file.Title, got)
		}
	}
}
