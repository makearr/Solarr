package mover_test

import (
	"errors"
	"path"
	"testing"

	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestPlaceOne_SaysWhichDestinationIsTaken(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for name, content := range map[string]string{"/in/a.mkv": "new", "/lib/a.mkv": "kept"} {
		if err := fsys.MkdirAll(path.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		file, err := fsys.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	_, err := mover.PlaceOne(t.Context(), fsys, "/in/a.mkv", "/lib/a.mkv", 3, nil)
	var taken *mover.DestinationTaken
	if !errors.As(err, &taken) || taken.Path != "/lib/a.mkv" {
		t.Fatalf("err = %v", err)
	}
}
