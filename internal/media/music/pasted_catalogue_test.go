package music_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/deezer"
)

func TestAdder_LookupReadsADeezerAddressOnlyWhenAskedTo(t *testing.T) {
	source := &searchingSource{}
	adder, _, _, _ := newAdder(t, source)
	catalogue := &fakeCatalogue{pressings: map[int64]deezer.Pressing{
		71: {Entry: entry(71, "Velvet Quarry", "album", "2004-05-01"), Artist: "Orla Fenwick"},
	}}
	adder.Catalogue = music.Catalogues{{Name: "deezer", Source: catalogue}}
	want := []media.AddCandidate{{
		Kind: music.AddKindAlbum, Provider: music.ProviderCatalogueAlbum, ExternalID: "deezer:71",
		Title: "Velvet Quarry", Subtitle: "Orla Fenwick", Year: 2004,
	}}
	look := func(query string, links bool) []media.AddCandidate {
		t.Helper()
		found, err := adder.LookupWorks(t.Context(), media.AddLookup{
			CategoryID: addLibraryID, Kind: music.AddKindAlbum, Query: query, Limit: 5, CatalogueLinks: links,
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	for _, query := range []string{"https://www.deezer.com/en/album/71?utm=1", "deezer.com/album/71", "https://deezer.com/pt-br/album/71/"} {
		if got := look(query, true); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, want %+v", query, got, want)
		}
	}
	asked := catalogue.calls
	for _, query := range []string{"https://www.deezer.com/en/album/71", "https://www.deezer.com/en/artist/71"} {
		links := query[len(query)-len("artist/71"):] == "artist/71"
		if got := look(query, links); len(got) != 0 || catalogue.calls != asked {
			t.Errorf("%q with links %t: %+v after %d catalogue calls", query, links, got, catalogue.calls-asked)
		}
	}
	if got := look("https://www.deezer.com/album/404", true); len(got) != 0 {
		t.Errorf("an unknown album: %+v", got)
	}
	adder.Catalogue[0].On = func() bool { return false }
	if got := look("https://www.deezer.com/album/71", true); len(got) != 0 {
		t.Errorf("switched off: %+v", got)
	}
}

// A release MusicBrainz lacks is named by its own provider, never under the other source's.
func TestRematch_TakesACatalogueReleaseUnderItsOwnProviderOnly(t *testing.T) {
	opened, _, fake := newCommitterEnv(t)
	identity := library.NewIdentity(opened)
	registered, err := library.NewPhysical(opened).RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "Nebo/Folder/01.flac", SizeBytes: 1, QuickHash: "a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	works, err := identity.ResolveWorks(t.Context(), fake.Now(), []library.WorkLink{{
		Provider: music.ProviderReleaseGroup, ExternalID: "wrong", Confidence: 1, RootFolderID: 1,
		MediaObjectID: registered[0].MediaObjectID, Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Wrong"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	albums := namedAlbums{mbid: "deezer:71"}
	for _, pair := range [][2]string{{music.ProviderReleaseGroup, "deezer:71"}, {music.ProviderCatalogueAlbum, "right"}} {
		if _, err := music.Rematch(t.Context(), fake, albums, identity, works[0], pair[0], pair[1]); !errors.Is(err, music.ErrUnsupportedProvider) {
			t.Errorf("%v: %v, want it refused", pair, err)
		}
	}
	target, err := music.Rematch(t.Context(), fake, albums, identity, works[0], music.ProviderCatalogueAlbum, "deezer:71")
	if err != nil {
		t.Fatal(err)
	}
	found, ok, err := identity.KnownWork(t.Context(), music.ProviderCatalogueAlbum, "deezer:71")
	if err != nil || !ok || found.WorkID != target || target == works[0] {
		t.Errorf("KnownWork = %d, %t, %v; want the new album %d", found.WorkID, ok, err, target)
	}
}
