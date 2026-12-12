package comic

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
	"github.com/makearr/Solarr/internal/metadata/metron"
)

// A series both sources list is one candidate, ComicVine's, with Metron's id kept; one only Metron lists stays Metron's.
func TestCreatorCandidatesJoinSeriesBySharedIDsAndKeepMetronOnes(t *testing.T) {
	vine := []comicvine.Series{{ID: 1001, Name: "Night Harbor", StartYear: 2019}, {ID: 1002, Name: "Old Lantern", StartYear: 1990}}
	metrons := []metron.Series{
		{ID: 55, Name: "Night Harbor", YearBegan: 2019, ComicVineID: 1001, GCDID: 500},
		{ID: 56, Name: "Harbor Lights", YearBegan: 2022},
		{ID: 57, Name: "Old Lantern (reprint)", YearBegan: 1991, ComicVineID: 1002},
	}
	held := func(provider, id string) (bool, error) { return provider == ProviderMetron && id == "56", nil }
	got, err := creatorCandidates(0, vine, metrons, held)
	if err != nil {
		t.Fatal(err)
	}
	want := []media.FollowCandidate{
		{Provider: ProviderMetron, ExternalID: "56", Title: "Harbor Lights", Year: 2022, Held: true},
		{Provider: ProviderComicVine, ExternalID: "1001", Title: "Night Harbor", Year: 2019, Also: map[string]string{ProviderMetron: "55", ProviderGCD: "500"}},
		{Provider: ProviderComicVine, ExternalID: "1002", Title: "Old Lantern", Year: 1990, Also: map[string]string{ProviderMetron: "57"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %+v, want %+v", got, want)
	}
	if since, _ := creatorCandidates(2020, vine, metrons, held); len(since) != 1 || since[0].ExternalID != "56" {
		t.Errorf("since 2020 = %+v, want Harbor Lights only", since)
	}
}
