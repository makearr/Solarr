package placer_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/moving/mover"
)

type oneRoot struct{ placer.Roots }

func (oneRoot) CategoryRoots() []settings.CategoryRoot {
	return []settings.CategoryRoot{{CategoryID: 1, RootFolderID: 2}}
}

func (oneRoot) RootFolder(id int64) (settings.RootFolder, bool) {
	return settings.RootFolder{ID: id, Path: "/shelf/music"}, id == 2
}

// A library's own file is only ever copied, whatever order imports are set to; a download keeps that order.
func TestMethods_ALibraryFileIsOnlyCopied(t *testing.T) {
	configured := []mover.PlaceMethod{mover.PlaceHardlink, mover.PlaceMove}
	p := placer.New(placer.Config{Roots: oneRoot{}, TransferLadder: func() []mover.PlaceMethod { return configured }})
	for source, want := range map[string][]mover.PlaceMethod{
		"/shelf/music/Orla Fenwick/01.flac": {mover.PlaceReflink, mover.PlaceCopy},
		"/shelf/musicology/01.flac":         configured,
		"/downloads/inbox":                  configured,
	} {
		if got := p.Methods(nil, source); !reflect.DeepEqual(got, want) {
			t.Errorf("Methods(%q) = %v, want %v", source, got, want)
		}
	}
	if got := p.Methods([]string{"move"}, "/shelf/music/01.flac"); !reflect.DeepEqual(got, []mover.PlaceMethod{mover.PlaceReflink, mover.PlaceCopy}) {
		t.Errorf("a download folder's own order moved a library file: %v", got)
	}
}
