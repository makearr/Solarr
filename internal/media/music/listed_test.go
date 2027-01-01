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
