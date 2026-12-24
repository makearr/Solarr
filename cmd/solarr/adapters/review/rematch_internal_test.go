package review

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
)

type rematchCalls []int64

func (r *rematchCalls) Rematch(_ context.Context, _, workID int64, _ media.Placement) (int64, error) {
	*r = append(*r, workID)
	return workID + 1, nil
}

// Files are only re-pointed by a library of the work's own type that serves every folder they are in.
func TestRematchWork_OnlyByALibraryThatHoldsTheFiles(t *testing.T) {
	env := newMoveEnv(t)
	calls := &rematchCalls{}
	env.resolver.Identity = library.NewIdentity(env.store)
	env.resolver.Rematching = func(string) (media.Rematching, bool) { return calls, true }
	workIn := func(id string, root int64) int64 {
		t.Helper()
		registered, err := library.NewPhysical(env.store).RegisterBatch(t.Context(), root, []library.PhysicalFile{{RelPath: id + "/a.mkv", SizeBytes: 1, QuickHash: id}})
		if err != nil {
			t.Fatal(err)
		}
		works, err := env.resolver.Identity.ResolveWorks(t.Context(), env.resolver.Clock.Now(), []library.WorkLink{{
			Provider: "tmdb", ExternalID: id, Confidence: 1, RootFolderID: root, MediaObjectID: registered[0].MediaObjectID,
			Work: library.WorkIdentity{MediaType: "movie", CanonicalTitle: id},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return works[0]
	}
	film, stray := workIn("Katupo", env.sourceRoot), workIn("Binip", env.destin)
	var monitored []int64
	env.resolver.Desired = library.NewDesired(env.store)
	env.resolver.Monitor = func(_ context.Context, workID int64) error {
		monitored = append(monitored, workID)
		return nil
	}
	if _, err := env.resolver.Desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{WorkID: film, CategoryID: env.films, ProfileID: 1, Monitored: true}); err != nil {
		t.Fatal(err)
	}
	ignored := workIn("Ozumi", env.sourceRoot)
	if _, err := env.resolver.Desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{WorkID: ignored, CategoryID: env.films, ProfileID: 1}); err != nil {
		t.Fatal(err)
	}

	if target, err := env.resolver.RematchWork(t.Context(), film, env.films, "tmdb", "9"); err != nil || target != film+1 {
		t.Fatalf("RematchWork = %d, %v", target, err)
	}
	if _, err := env.resolver.RematchWork(t.Context(), ignored, env.films, "tmdb", "9"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(monitored, []int64{film + 1}) {
		t.Errorf("monitored %v, want only what the monitored work's files moved to", monitored)
	}
	for name, try := range map[string]struct{ work, category int64 }{
		"a library of another type":  {film, env.shows},
		"a folder it does not serve": {stray, env.films},
		// The series library serves this folder, so only the type tells them apart.
		"a work of another type in its folder": {stray, env.shows},
	} {
		if _, err := env.resolver.RematchWork(t.Context(), try.work, try.category, "tmdb", "9"); !errors.Is(err, apiserver.ErrInvalidChoice) {
			t.Errorf("%s: err = %v, want refused", name, err)
		}
	}
	if len(*calls) != 2 {
		t.Errorf("rematched %v, want only the two allowed", *calls)
	}
}
