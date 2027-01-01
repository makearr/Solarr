package batch_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestTheVideosTitleNamesAFileWhosePathSaysNothing(t *testing.T) {
	titled := func(title string) batch.ScannedFile {
		file := batch.ScannedFile{}
		file.Probe.Tags = mediatool.Tags{"title": title}
		return file
	}
	for _, c := range []struct {
		path, title, source, want string
		inPlace                   bool
	}{
		{"q7hd82kd9sla0pz1/k2j4h5g6f7d8s9a0.mkv", "Copper Lantern (2011)", "/media/films", "Copper Lantern (2011).mkv", true},
		{"00001.mkv", "Copper/Lantern 2011", "/media/films", "Copper Lantern 2011.mkv", true},
		{"Copper Lantern/00001.mkv", "Other Film (1999)", "/media/films", "Copper Lantern/00001.mkv", true},
		{"00001.mkv", "Visit our site", "/media/films", "00001.mkv", true},
		{"00001.mkv", "Copper Lantern (2011)", "/downloads/Night.Harbour.2012.1080p", "00001.mkv", false},
		{"00001.mkv", "", "/media/films", "00001.mkv", true},
	} {
		request := batch.MatchRequest{SourcePath: c.source, InPlace: c.inPlace, Scanned: map[string]batch.ScannedFile{c.path: titled(c.title)}}
		if got := request.NameOf(c.path); got != c.want {
			t.Errorf("NameOf(%q) titled %q = %q, want %q", c.path, c.title, got, c.want)
		}
	}
}
