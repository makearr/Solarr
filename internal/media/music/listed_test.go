package music_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

type listedNames map[string][]library.Standing

func (l listedNames) StandingFor(_ context.Context, _ string, _ int64, entity, name string) []library.Standing {
	return l[entity+":"+library.AliasKey(name)]
}

func TestAListedArtistAndAlbumNameAreSearchedAndCompared(t *testing.T) {
	lists := listedNames{
		"person:" + library.AliasKey("The Wardens"):  {{Name: "Lantern Wardens"}},
		"work:" + library.AliasKey("Harbour Nights"): {{Name: "Harbour Lights"}},
	}
	var asked []string
	search := func(_ context.Context, artist, title string) ([]musicbrainz.ReleaseGroupMatch, error) {
		asked = append(asked, artist+" - "+title)
		if artist != "Lantern Wardens" && title != "Harbour Lights" {
			return nil, nil
		}
		return []musicbrainz.ReleaseGroupMatch{{ReleaseGroup: musicbrainz.ReleaseGroup{MBID: "g1", Title: "Harbour Lights"}, ArtistCredit: "Lantern Wardens"}}, nil
	}
	found, err := music.SearchListed(t.Context(), lists, "The Wardens", "Harbour Nights", search)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"The Wardens - Harbour Nights", "Lantern Wardens - Harbour Nights", "The Wardens - Harbour Lights"}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	if len(found) != 1 || found[0].ArtistCredit != "The Wardens" || !reflect.DeepEqual(found[0].Aliases, []string{"Harbour Nights"}) {
		t.Errorf("found = %+v", found)
	}
}

// oneLibrarys is a list limited to one library.
type oneLibrarys struct{ listedNames }

func (l oneLibrarys) StandingFor(ctx context.Context, mediaType string, categoryID int64, entity, name string) []library.Standing {
	if categoryID != 7 {
		return nil
	}
	return l.listedNames.StandingFor(ctx, mediaType, categoryID, entity, name)
}

func TestAListLimitedToTheIdentifiedLibraryIsRead(t *testing.T) {
	lists := oneLibrarys{listedNames{"person:" + library.AliasKey("The Wardens"): {{Name: "Lantern Wardens"}}}}
	for categoryID, want := range map[int64]int{7: 2, 8: 1} {
		asked := 0
		search := func(context.Context, string, string) ([]musicbrainz.ReleaseGroupMatch, error) {
			asked++
			return nil, nil
		}
		if _, err := music.SearchListed(musicbrainz.ForLibrary(t.Context(), categoryID), lists, "The Wardens", "Harbour Nights", search); err != nil {
			t.Fatal(err)
		}
		if asked != want {
			t.Errorf("library %d: %d searches, want %d", categoryID, asked, want)
		}
	}
}
