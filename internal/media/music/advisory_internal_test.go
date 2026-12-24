package music

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

func TestReleaseAdvisory(t *testing.T) {
	for _, one := range []struct {
		name, album string
		want        settings.Advisory
	}{
		{"Katupoken - Nebo (Clean) 2001 FLAC", "Nebo", settings.AdvisoryClean},
		{"Katupoken-Nebo-EXPLICIT-WEB-2001", "Nebo", settings.AdvisoryExplicit},
		{"Katupoken - Nebo 2001 FLAC", "Nebo", ""},
		// The album's own name is not a mark.
		{"Katupoken - Clean Slate 2001 FLAC", "Clean Slate", ""},
		{"Katupoken - Clean Slate (Explicit) FLAC", "Clean Slate", settings.AdvisoryExplicit},
		{"Katupoken - Nebo (Clean and Explicit) FLAC", "Nebo", ""},
		{"Katupoken - Nebo Cleaned FLAC", "Nebo", ""},
	} {
		if got := releaseAdvisory(one.name, "Katupoken", one.album); got != one.want {
			t.Errorf("releaseAdvisory(%q) = %q, want %q", one.name, got, one.want)
		}
	}
}

func TestWithAdvisoryPreference(t *testing.T) {
	for _, one := range []struct {
		prefer, have settings.Advisory
		want         float64
	}{
		{settings.AdvisoryClean, settings.AdvisoryClean, 10},
		{settings.AdvisoryClean, settings.AdvisoryExplicit, -10},
		{settings.AdvisoryClean, "", 0},
		{"", settings.AdvisoryExplicit, 0},
	} {
		decision := withAdvisoryPreference(model.Decision{Outcome: model.OutcomeAccept}, one.prefer, one.have)
		if decision.Score() != one.want || decision.Outcome != model.OutcomeAccept {
			t.Errorf("prefer %q, marked %q: score %v, outcome %v", one.prefer, one.have, decision.Score(), decision.Outcome)
		}
	}
}

func TestChooseRelease_ThePreferenceBreaksATie(t *testing.T) {
	marked := func(id, comment string, titles ...string) musicbrainz.Release {
		one := release(id, "official", "2001", titles...)
		one.Disambiguation = comment
		return one
	}
	releases := []musicbrainz.Release{
		marked("a", "explicit", "Detisisu Binip", "Pugabup"), marked("b", "clean", "Detisisu Binip", "Pugabup"),
		marked("c", "clean", "Something Else"),
	}
	chosen := func(among []musicbrainz.Release, prefer settings.Advisory) string {
		choice, ok := chooseRelease(trauma, among, files("Detisisu Binip", "Pugabup"), prefer)
		if !ok {
			t.Fatalf("nothing chosen preferring %q", prefer)
		}
		return choice.Release.MBID
	}

	for prefer, want := range map[settings.Advisory]string{settings.AdvisoryClean: "b", settings.AdvisoryExplicit: "a"} {
		if got := chosen(releases, prefer); got != want {
			t.Errorf("preferring %q chose %q, want %q", prefer, got, want)
		}
	}
	// A clean edition the files do not fit never beats one they do.
	if got := chosen([]musicbrainz.Release{releases[0], releases[2]}, settings.AdvisoryClean); got != "a" {
		t.Errorf("chose %q over the edition the files fit", got)
	}
}

func TestYardstick_TheSearchScoresAMarkedRelease(t *testing.T) {
	wanted := match.Candidate{Identity: match.Identity{Title: "Nebo"}}
	search := yardstick{wantedArtist: "Katupoken", target: wanted, albumTarget: wanted, rules: []judge.RankedProfile{{}}, advisory: settings.AdvisoryClean}
	finds := search.evaluate([]indexer.RawItem{{Title: "Katupoken - Nebo (Explicit) FLAC"}}, IndexerConn{})
	if len(finds) != 1 || !slices.ContainsFunc(finds[0].Decision.Components, func(c model.ScoreComponent) bool {
		return c.Rule == "advisory" && c.Delta == -10
	}) {
		t.Errorf("finds = %+v, want the explicit release marked down", finds)
	}
}
