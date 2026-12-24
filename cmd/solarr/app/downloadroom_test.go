package app

import (
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/platform/fsx"
)

type folderRoom struct {
	fsx.FS
	free map[string]int64
}

func (f folderRoom) DiskUsage(path string) (int64, int64, error) {
	room, found := f.free[path]
	if !found {
		return 0, 0, errors.New("not mounted")
	}
	return 100, room, nil
}

func TestMostFree_TakesTheRoomiestFolderThatCanBeMeasured(t *testing.T) {
	fsys := folderRoom{free: map[string]int64{"/a": 10, "/b": 30}}
	if free, measured := mostFree(fsys, []string{"/gone", "/a", "/b"}); !measured || free != 30 {
		t.Errorf("mostFree = %d, %v", free, measured)
	}
	if _, measured := mostFree(fsys, []string{"/gone"}); measured {
		t.Error("a folder that cannot be measured was counted")
	}
}
