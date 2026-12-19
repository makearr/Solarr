package music

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

func TestBestCopiesFirst_PutsTheLosslessCopyOfATrackFirst(t *testing.T) {
	file := func(relPath, codec string) works.RecordedFile {
		observed := scan.Observed{File: scan.Found{RelPath: relPath}}
		observed.Probe.Measured = mediatool.Measured{AudioCodec: codec}
		return works.RecordedFile{Observed: observed}
	}
	files := []works.RecordedFile{
		file("A/01 One.mp3", "mp3"), file("A/02 Two.flac", "flac"), file("A/01 One.flac", "flac"), file("A/03 Three.mp3", "mp3"),
	}
	var got []string
	for _, one := range bestCopiesFirst(files) {
		got = append(got, one.Observed.File.RelPath)
	}
	if want := []string{"A/01 One.flac", "A/01 One.mp3", "A/02 Two.flac", "A/03 Three.mp3"}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
}
