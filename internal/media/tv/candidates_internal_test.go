package tv

import "testing"

func TestIdentifications_AHitIsNamedByTheProviderThatHasAnIdForIt(t *testing.T) {
	var got []string
	for _, one := range identifications([]Candidate{{TVDBID: 5, TMDBID: 9, Title: "a"}, {TMDBID: 7, Title: "b"}, {Title: "c"}}) {
		got = append(got, one.ExternalID.Provider+":"+one.ExternalID.ExternalID)
	}
	if len(got) != 2 || got[0] != "tvdb:5" || got[1] != "tmdb:7" {
		t.Errorf("identifications = %v, want tvdb:5 and tmdb:7", got)
	}
}
