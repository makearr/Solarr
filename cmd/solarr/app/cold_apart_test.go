package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/service/coldstorage"
	"github.com/makearr/Solarr/internal/service/federation"
)

// What can be settled without asking: a person's "same folder" forbids a removal, and a folder that may not be written
// proves nothing.
func TestColdApart_NothingLeavesUnasked(t *testing.T) {
	ctx := t.Context()
	p := newGoldenServer(t).process
	peer, err := p.cache.SavePeer(ctx, clock.NewSystem(), settings.NewPeer{InstanceID: "there", Name: "there", URL: "http://192.0.2.1", State: settings.PeerActive})
	if err != nil {
		t.Fatal(err)
	}
	link := settings.PeerLibrary{PeerID: peer.ID}
	if err := p.cache.SetPeerPath(ctx, settings.PeerPath{PeerID: peer.ID, PeerRootID: 2, PeerPath: "/a", Source: settings.PeerPathManual, State: settings.PeerPathShared}); err != nil {
		t.Fatal(err)
	}
	writable := settings.RootFolder{Path: t.TempDir(), Online: true, Writable: true}
	locked := writable
	locked.ReadOnly = true
	for name, one := range map[string]struct {
		root  settings.RootFolder
		their int64
		want  coldstorage.ColdBusy
	}{
		"said to be shared": {writable, 2, coldstorage.KeptShared},
		"a read-only root":  {locked, 3, coldstorage.KeptUnwritable},
	} {
		if got := p.coldApart(ctx, link, one.root, one.root.Path+"/film.mkv", coldstorage.PeerCopy{Root: one.their}); got != one.want {
			t.Errorf("%s: %q, want %q", name, got, one.want)
		}
	}
}

// otherInstance holds one copy of a file, in the folder named.
type otherInstance struct {
	held   instancelink.HeldFile
	copyAt string
	sum    string
	away   bool
}

func (o *otherInstance) Online(int64) bool { return !o.away }

func (o *otherInstance) AskHave(context.Context, instancelink.Item) []federation.PeerHaving {
	return []federation.PeerHaving{{PeerID: 1, Having: instancelink.Having{Files: []instancelink.HeldFile{o.held}}}}
}

func (o *otherInstance) SeesBeside(_ context.Context, _, _ int64, proof pathmatch.Proof) (bool, error) {
	return pathmatch.Beside(fsx.NewOS(), o.copyAt, proof, func(time.Duration) {}), nil
}

func (o *otherInstance) Digest(context.Context, int64, int64) (int64, string, error) {
	return o.held.Size, o.sum, nil
}

// The preview promises what the pass does: nothing from a folder both use, and the file where the copy is another one.
func TestCold_PreviewAndPassAgree(t *testing.T) {
	ctx := t.Context()
	disk := fsx.NewOS()
	const content = "a film of sorts"
	for name, one := range map[string]struct {
		shared, away bool
		leaves       int
		kept         []string
	}{
		"the same folder": {shared: true, kept: []string{"shared_folder"}},
		"a second copy":   {leaves: 1, kept: []string{}},
		"the peer away":   {away: true, kept: []string{"peer_offline"}},
	} {
		server := newGoldenServer(t)
		p := server.process
		libraries := server.seedLibraries(t)
		var item, category int64
		if err := p.library.Read().QueryRowContext(ctx, "SELECT id, category_id FROM desired_item WHERE work_id = ?", libraries.album).Scan(&item, &category); err != nil {
			t.Fatal(err)
		}
		dir, elsewhere := t.TempDir(), t.TempDir()
		for _, folder := range []string{dir, elsewhere} {
			file, err := disk.Create(path.Join(folder, "01.flac"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(file, content); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
		}
		root, err := p.cache.CreateRootFolder(ctx, dir, "cold")
		if err != nil {
			t.Fatal(err)
		}
		if err := p.cache.AttachRootFolder(ctx, settings.CategoryRoot{CategoryID: category, RootFolderID: root.ID, Weight: 1, AcceptsNew: true}); err != nil {
			t.Fatal(err)
		}
		if err := p.cache.SetRootFolderCapacity(ctx, root.ID, settings.RootFolderCapacity{Writable: true, TotalBytes: 1 << 40, FreeBytes: 1 << 40}); err != nil {
			t.Fatal(err)
		}
		hash, err := library.QuickHash(disk, path.Join(dir, "01.flac"), int64(len(content)))
		if err != nil {
			t.Fatal(err)
		}
		files, err := library.NewPhysical(p.library).RegisterBatch(ctx, root.ID, []library.PhysicalFile{{RelPath: "01.flac", SizeBytes: int64(len(content)), QuickHash: hash, FirstSeenAt: time.Unix(1, 0)}})
		if err != nil {
			t.Fatal(err)
		}
		syncExec(t, p.library, `DELETE FROM desired_item_file`)
		syncExec(t, p.library, `INSERT INTO desired_item_file (desired_item_id, media_object_id, role, media_ref, added_at) VALUES (?, ?, 'primary', '', 1)`, item, files[0].MediaObjectID)
		sum := sha256.Sum256([]byte(content))
		other := &otherInstance{
			held: instancelink.HeldFile{MediaObjectID: 5, RootFolderID: 2, FileKey: instancelink.FileKey{Size: int64(len(content)), QuickHash: hash}},
			sum:  hex.EncodeToString(sum[:]), copyAt: path.Join(elsewhere, "01.flac"), away: one.away,
		}
		if one.shared {
			other.copyAt = path.Join(dir, "01.flac")
		}
		p.coldStandIn = other
		link := settings.PeerLibrary{PeerID: 1, CategoryID: category}

		leave, _, kept, err := coldView{p: p}.Preview(ctx, link)
		if err != nil || leave.Files != one.leaves || !slices.Equal(kept, one.kept) {
			t.Errorf("%s: preview %d files, kept %q, %v", name, leave.Files, kept, err)
		}
		if err := p.coldPass(ctx, link); err != nil {
			t.Fatal(err)
		}
		_, gone := disk.Stat(path.Join(dir, "01.flac"))
		if (gone != nil) != (one.leaves == 1) {
			t.Errorf("%s: the preview said %d leave, the file after the pass: %v", name, one.leaves, gone)
		}
		if got := (coldView{p: p}).Kept(link); !one.away && !slices.Equal(got, one.kept) && len(got)+len(one.kept) > 0 {
			t.Errorf("%s: the pass kept for %q, the preview for %q", name, got, one.kept)
		}
	}
}
