package app

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/scanning/probe"
	"github.com/makearr/Solarr/internal/service/federation"
)

func TestPeerAnswers_AnotherVersionIsIgnored(t *testing.T) {
	phash := uint64(7)
	key := instancelink.FileKey{Size: 10, QuickHash: "aa"}
	files := map[instancelink.FileKey][]int64{key: {4}}
	want := probe.Wanted{StashPhash: true, Previews: true, Fingerprint: true}
	fact := func(peer int64, stash, prints, preview int64) federation.PeerFact {
		return federation.PeerFact{PeerID: peer, FileFact: instancelink.FileFact{FileKey: key, MediaObjectID: peer * 100,
			StashPhash: &phash, Fingerprint: library.EncodeFingerprint([]uint32{1}),
			StashPhashVersion: stash, FingerprintVersion: prints, PreviewVersion: preview, HasFrame: true}}
	}

	facts, pictures := peerAnswers([]federation.PeerFact{fact(1, library.StashPhashVersion+1, library.FingerprintVersion+1, library.PreviewVersion-1)}, files, want)
	if wanted := (map[int64]probe.Facts{4: {}}); !reflect.DeepEqual(facts, wanted) || len(pictures) != 0 {
		t.Fatalf("an old version counted: %+v %+v", facts, pictures)
	}

	// Partial answers add up, the first of two wins.
	facts, pictures = peerAnswers([]federation.PeerFact{
		fact(1, library.StashPhashVersion, library.FingerprintVersion+1, library.PreviewVersion-1),
		fact(2, library.StashPhashVersion+1, library.FingerprintVersion, library.PreviewVersion),
		fact(3, library.StashPhashVersion, library.FingerprintVersion, library.PreviewVersion),
	}, files, want)
	if wanted := (map[int64]probe.Facts{4: {StashPhash: &phash, Fingerprint: []uint32{1}}}); !reflect.DeepEqual(facts, wanted) {
		t.Fatalf("facts = %+v", facts)
	}
	if pictures[4].PeerID != 2 {
		t.Fatalf("pictures from %d, want the first current one", pictures[4].PeerID)
	}

	if facts, pictures := peerAnswers([]federation.PeerFact{fact(2, library.StashPhashVersion, library.FingerprintVersion, library.PreviewVersion)}, files, probe.Wanted{}); !reflect.DeepEqual(facts, map[int64]probe.Facts{4: {}}) || len(pictures) != 0 {
		t.Fatalf("unwanted facts taken: %+v %+v", facts, pictures)
	}
}
