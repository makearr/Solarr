package music_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// namedAlbums answers one album for any id, or fails.
type namedAlbums struct {
	musicbrainz.Provider
	mbid string
	err  error
}

func (n namedAlbums) Album(context.Context, musicbrainz.Priority, string, string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	return musicbrainz.ReleaseGroup{MBID: n.mbid, Title: "Binip", PrimaryType: "Album"}, musicbrainz.Release{}, n.err
}

// Fix a wrong match: only the album's own files move, a failed lookup changes nothing, and a second run finishes one
// that stopped halfway.
func TestRematch(t *testing.T) {
	opened, _, fake := newCommitterEnv(t)
	identity := library.NewIdentity(opened)
	registered, err := library.NewPhysical(opened).RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "Nebo/Folder/01.flac", SizeBytes: 1, QuickHash: "a"},
		{RelPath: "Nebo/Folder/02.flac", SizeBytes: 2, QuickHash: "b"},
		{RelPath: "Nebo/Folder/neighbour.flac", SizeBytes: 3, QuickHash: "c"},
	})
	if err != nil {
		t.Fatal(err)
	}
	link := func(id string, object int64) library.WorkLink {
		return library.WorkLink{
			Provider: music.ProviderReleaseGroup, ExternalID: id, Confidence: 1, RootFolderID: 1, MediaObjectID: object,
			Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: id},
		}
	}
	works, err := identity.ResolveWorks(t.Context(), fake.Now(), []library.WorkLink{
		link("wrong", registered[0].MediaObjectID), link("wrong", registered[1].MediaObjectID), link("neighbour", registered[2].MediaObjectID),
	})
	if err != nil {
		t.Fatal(err)
	}
	wrong, neighbour := works[0], works[2]
	files := func(workID int64) []int64 {
		t.Helper()
		roots, err := identity.WorkFileRoots(t.Context(), workID)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, file := range roots {
			ids = append(ids, file.MediaObjectID)
		}
		return ids
	}
	both := []int64{registered[0].MediaObjectID, registered[1].MediaObjectID}

	down := errors.New("source down")
	if _, err := music.Rematch(t.Context(), fake, namedAlbums{err: down}, identity, wrong, music.ProviderReleaseGroup, "right"); !errors.Is(err, down) {
		t.Fatalf("err = %v, want the source's", err)
	}
	if _, found, err := identity.KnownWork(t.Context(), music.ProviderReleaseGroup, "right"); err != nil || found || !slices.Equal(files(wrong), both) {
		t.Fatalf("after a failed lookup: right found %t, wrong holds %v, %v; want nothing changed", found, files(wrong), err)
	}
	if _, err := music.Rematch(t.Context(), fake, namedAlbums{mbid: "wrong"}, identity, wrong, music.ProviderReleaseGroup, "wrong"); !errors.Is(err, library.ErrSameWork) || !slices.Equal(files(wrong), both) {
		t.Fatalf("naming the same album: %v, holds %v; want refused with both files", err, files(wrong))
	}

	// A run that stopped after its first batch: each file is on exactly one of the two.
	target, err := identity.RepointFiles(t.Context(), fake.Now(), wrong, []library.WorkLink{link("right", both[0])})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files(wrong), both[1:]) || !slices.Equal(files(target), both[:1]) {
		t.Fatalf("halfway: wrong %v, right %v", files(wrong), files(target))
	}
	again, err := music.Rematch(t.Context(), fake, namedAlbums{mbid: "right"}, identity, wrong, music.ProviderReleaseGroup, "merged-id")
	if err != nil || again != target {
		t.Fatalf("Rematch = %d, %v; want the same album %d, by the id the source merged into", again, err, target)
	}
	if !slices.Equal(files(target), both) || len(files(wrong)) != 0 {
		t.Errorf("after: right %v, wrong %v", files(target), files(wrong))
	}
	if !slices.Equal(files(neighbour), []int64{registered[2].MediaObjectID}) {
		t.Errorf("neighbour holds %v; another album's file in the same folder stays", files(neighbour))
	}
	if _, found, err := identity.KnownWork(t.Context(), music.ProviderReleaseGroup, "wrong"); err != nil || found {
		t.Errorf("the emptied album is still there: %t, %v", found, err)
	}
	manual, err := library.NewUnidentified(opened).ManuallyIdentified(t.Context(), both)
	if err != nil || !manual[both[0]] || !manual[both[1]] {
		t.Errorf("manual = %v, %v; want both recorded, so no scan matches them elsewhere", manual, err)
	}
}
