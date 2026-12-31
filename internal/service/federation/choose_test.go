package federation

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/platform/instancelink"
)

func TestChoose(t *testing.T) {
	file := func(size int64, parts ...string) instancelink.HeldFile {
		return instancelink.HeldFile{FileKey: instancelink.FileKey{Size: size, QuickHash: "h"}, Parts: parts}
	}
	answer := func(peer int64, files ...instancelink.HeldFile) PeerHaving {
		return PeerHaving{PeerID: peer, Having: instancelink.Having{Files: files}}
	}
	none := func(instancelink.FileKey) bool { return false }
	for name, one := range map[string]struct {
		answers  []PeerHaving
		ownFiles int
		ownParts []string
		tried    func(instancelink.FileKey) bool
		peer     int64
		want     []instancelink.HeldFile
	}{
		"the largest of a whole": {[]PeerHaving{answer(1, file(5), file(9))}, 0, nil, none, 1, []instancelink.HeldFile{file(9)}},
		"a whole already held":   {[]PeerHaving{answer(1, file(5))}, 1, nil, none, 0, nil},
		"only lacking parts, none twice": {[]PeerHaving{answer(1, file(1, "a"), file(2, "b"), file(3, "b"), file(4, "c"))}, 1, []string{"a"}, none, 1,
			[]instancelink.HeldFile{file(2, "b"), file(4, "c")}},
		"a tried file is not asked again": {[]PeerHaving{answer(1, file(9)), answer(2, file(5))}, 0, nil,
			func(key instancelink.FileKey) bool { return key.Size == 9 }, 2, []instancelink.HeldFile{file(5)}},
		"a file that also covers a held part is left": {[]PeerHaving{answer(1, file(1, "a", "b"))}, 1, []string{"a"}, none, 0, nil},
		"nobody": {nil, 0, nil, none, 0, nil},
	} {
		peer, files := Choose(one.answers, one.ownFiles, one.ownParts, one.tried)
		if peer.PeerID != one.peer || !reflect.DeepEqual(files, one.want) {
			t.Errorf("%s: peer %d files %+v", name, peer.PeerID, files)
		}
	}
}
