package settings_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

func peerCache(t *testing.T) (*settings.Cache, settings.Peer) {
	t.Helper()
	cache, fake := newCache(t)
	cipher, err := secrets.New(testCipherKey())
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	saved, err := cache.SavePeer(t.Context(), fake, settings.NewPeer{
		InstanceID: "far", Name: "Cellar", URL: "http://cellar:5454", Key: "mnx_there", State: settings.PeerWaiting, AcceptsChanges: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return cache, saved
}

// The key is sealed, a second save of the same instance changes the row and keeps what was chosen for it.
func TestSavePeer(t *testing.T) {
	cache, saved := peerCache(t)
	saved.FetchFiles, saved.FetchLimitKbps = false, 500
	if err := cache.SetPeerOptions(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	_, fake := newCache(t)
	again, err := cache.SavePeer(t.Context(), fake, settings.NewPeer{InstanceID: "far", Name: "Attic", Key: "mnx_new", State: settings.PeerActive})
	if err != nil {
		t.Fatal(err)
	}
	peers := cache.Snapshot().Peers()
	if len(peers) != 1 || again.ID != saved.ID || peers[0].Name != "Attic" || peers[0].State != settings.PeerActive ||
		peers[0].FetchFiles || peers[0].FetchLimitKbps != 500 || !peers[0].ShareMetadata || peers[0].SyncWatch || peers[0].IPMode != settings.PeerIPAuto {
		t.Fatalf("peers = %+v", peers)
	}
	key, err := cache.PeerKey(saved.ID)
	if err != nil || key.Reveal() != "mnx_new" {
		t.Errorf("key = %v %v", key.Reveal(), err)
	}
}

// A name given here wins over the reported one until it is emptied.
func TestPeerLocalName(t *testing.T) {
	cache, saved := peerCache(t)
	saved.LocalName = "Shed"
	if err := cache.SetPeerOptions(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetPeerHello(t.Context(), saved.ID, "Attic", true); err != nil {
		t.Fatal(err)
	}
	peer, _ := cache.Snapshot().Peer(saved.ID)
	if peer.Name != "Shed" || peer.ReportedName != "Attic" {
		t.Fatalf("named %q, reported %q", peer.Name, peer.ReportedName)
	}
	peer.LocalName = ""
	if err := cache.SetPeerOptions(t.Context(), peer); err != nil {
		t.Fatal(err)
	}
	if peer, _ = cache.Snapshot().Peer(saved.ID); peer.Name != "Attic" {
		t.Errorf("name after emptying = %q", peer.Name)
	}
}

// G10: detection never replaces what a person set for a folder.
func TestSetPeerPath_ManualWins(t *testing.T) {
	cache, peer := peerCache(t)
	for _, path := range []settings.PeerPath{
		{PeerID: peer.ID, PeerRootID: 1, PeerPath: "/a", LocalPath: "/mine", Source: settings.PeerPathManual, State: settings.PeerPathShared},
		{PeerID: peer.ID, PeerRootID: 1, PeerPath: "/a", Source: settings.PeerPathAuto, State: settings.PeerPathUnique},
		{PeerID: peer.ID, PeerRootID: 2, PeerPath: "/b", Source: settings.PeerPathAuto, State: settings.PeerPathUnique},
	} {
		if err := cache.SetPeerPath(t.Context(), path); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := cache.PeerPaths(t.Context(), peer.ID)
	if err != nil || len(paths) != 2 || paths[0].LocalPath != "/mine" || paths[0].State != settings.PeerPathShared || paths[1].State != settings.PeerPathUnique {
		t.Fatalf("paths = %+v %v", paths, err)
	}
	if err := cache.ForgetPeerPath(t.Context(), peer.ID, 1); err != nil {
		t.Fatal(err)
	}
	if paths, _ = cache.PeerPaths(t.Context(), peer.ID); len(paths) != 1 {
		t.Errorf("after forget = %+v", paths)
	}
}

// Deleting a peer takes its folders with it.
func TestDeletePeer(t *testing.T) {
	cache, peer := peerCache(t)
	if err := cache.SetPeerPath(t.Context(), settings.PeerPath{PeerID: peer.ID, PeerRootID: 1, PeerPath: "/a", Source: settings.PeerPathAuto, State: settings.PeerPathUnknown}); err != nil {
		t.Fatal(err)
	}
	if err := cache.DeletePeer(t.Context(), peer.ID); err != nil {
		t.Fatal(err)
	}
	paths, err := cache.PeerPaths(t.Context(), peer.ID)
	if err != nil || len(paths) != 0 || len(cache.Snapshot().Peers()) != 0 {
		t.Errorf("left: %+v %v", paths, err)
	}
}
