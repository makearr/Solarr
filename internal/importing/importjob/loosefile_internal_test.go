package importjob

import (
	"path"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// A loose file brings the companions named after it, never another download's file, and its own name is the release's.
func TestUnitsRoot(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for _, file := range []string{"/dl/Film.2001.mkv", "/dl/Film.2001.de.srt", "/dl/Film.2001.mp4", "/dl/Film.2001 Extra.srt", "/dl/Other.srt", "/dl/Folder/a.mkv"} {
		if err := fsys.MkdirAll(path.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		w, err := fsys.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
	}
	if root, own := unitsRoot(fsys, "/dl/Film.2001.mkv"); root != "/dl" || !reflect.DeepEqual(own, []string{"Film.2001.mkv", "Film.2001.de.srt"}) {
		t.Errorf("loose file = %q, %q", root, own)
	}
	if root, own := unitsRoot(fsys, "/dl/Folder"); root != "/dl/Folder" || own != nil {
		t.Errorf("folder = %q, %q", root, own)
	}
	if got := nameOfSource("/dl/Film.2001.mkv", true); got != "Film.2001" {
		t.Errorf("name = %q", got)
	}
}
