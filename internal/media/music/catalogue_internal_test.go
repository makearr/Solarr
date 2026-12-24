package music

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

type cataloguedAlbums struct{ *isrcAlbums }

func (cataloguedAlbums) Album(_ context.Context, _ musicbrainz.Priority, group, _ string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	return musicbrainz.ReleaseGroup{MBID: group, Title: "Nebo", PrimaryType: "Album", ArtistCredit: []musicbrainz.ArtistCredit{{Name: "Vakor"}}}, musicbrainz.Release{}, nil
}

func (cataloguedAlbums) CatalogueAlbums(_ context.Context, artist string) []string {
	if artist == "Vakor" {
		return []string{"deezer:5"}
	}
	return nil
}

// A folder of a release MusicBrainz lacks is matched to the held one, under the catalogue's own external id.
func TestIdentifyAlbum_MatchesAHeldCatalogueRelease(t *testing.T) {
	release := tracklist("Vakor One", "Vakor Two", "Vakor Three")
	release.MBID, release.Title = "deezer:5", "Nebo"
	lookup := cataloguedAlbums{&isrcAlbums{idLookup: &idLookup{}, releases: []musicbrainz.Release{release}}}
	var locals []LocalTrack
	for i, title := range []string{"Vakor One", "Vakor Two", "Vakor Three"} {
		locals = append(locals, LocalTrack{
			Track: i + 1, Title: Claim{Value: title, Provenance: ProvenanceTag}, Artist: Claim{Value: "Vakor", Provenance: ProvenanceTag},
		})
	}

	decision, err := IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, Seeds{})

	if err != nil || decision.Outcome != AlbumIdentified || decision.Best.Candidate.Recall != RecallCatalogue {
		t.Fatalf("decision = %+v, %v", decision, err)
	}
	identified := AlbumCandidates(decision)[0].ExternalID
	if identified.Provider != ProviderCatalogueAlbum || identified.ExternalID != "deezer:5" {
		t.Errorf("external id = %+v", identified)
	}
	if got := releaseEditionLink("deezer:5", 1).Provider; got != ProviderCatalogueRelease {
		t.Errorf("edition provider = %q", got)
	}
}

func TestSameRelease(t *testing.T) {
	release := func(barcode, date string, tracks int) musicbrainz.Release {
		return musicbrainz.Release{Barcode: barcode, Date: date, Media: []musicbrainz.Medium{{Tracks: make([]musicbrainz.Track, tracks)}}}
	}
	held := heldRelease{barcode: "0724384960650", year: 2010, tracks: 10}
	for name, test := range map[string]struct {
		release musicbrainz.Release
		want    bool
	}{
		"the barcode":                        {release("724384960650", "1990", 3), true},
		"year within one and as many tracks": {release("", "2011", 10), true},
		"another number of tracks":           {release("", "2010", 11), false},
		"two years apart":                    {release("", "2012", 10), false},
		"no year":                            {release("", "", 10), false},
	} {
		if got := sameRelease(held, test.release); got != test.want {
			t.Errorf("%s = %v, want %v", name, got, test.want)
		}
	}
}
