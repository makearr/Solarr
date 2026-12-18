package subtitles

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
)

func TestScore(t *testing.T) {
	target := Target{FileName: "Invented.Film.2010.1080p.BluRay.x264-GRP.mkv", Title: "Invented Film", Year: 2010, Language: "en", HearingImpaired: "any"}
	cases := []struct {
		name      string
		candidate subtitleprovider.Candidate
		want      Decision
	}{
		{"hash match and the same release", subtitleprovider.Candidate{Language: "en", HashMatch: true, Release: "Invented.Film.2010.1080p.BluRay.x264-GRP", FeatureTitle: "Invented Film", FeatureYear: 2010},
			Decision{Score: 100, Components: []Component{{"hash", 40}, {"release_group", 20}, {"source", 12}, {"resolution", 8}, {"title", 10}, {"numbering", 10}}}},
		{"release likeness alone reaches the default threshold", subtitleprovider.Candidate{Language: "en", Release: "Invented.Film.2010.1080p.BluRay.x264-GRP"},
			Decision{Score: 60, Components: []Component{{"release_group", 20}, {"source", 12}, {"resolution", 8}, {"title", 10}, {"numbering", 10}}}},
		{"another release of the same film", subtitleprovider.Candidate{Language: "en", Release: "Invented.Film.2010.720p.WEB-DL-OTHER", FeatureTitle: "Invented Film", FeatureYear: 2010},
			Decision{Score: 20, Components: []Component{{"title", 10}, {"numbering", 10}}}},
		{"another language", subtitleprovider.Candidate{Language: "de", HashMatch: true}, Decision{Rejected: RejectLanguage}},
		{"a forced track is not a full one", subtitleprovider.Candidate{Language: "en", Forced: true, HashMatch: true}, Decision{Rejected: RejectForced}},
		{"another film", subtitleprovider.Candidate{Language: "en", HashMatch: true, FeatureTitle: "Different Picture", FeatureYear: 2010}, Decision{Rejected: RejectTitle}},
		{"another year", subtitleprovider.Candidate{Language: "en", HashMatch: true, FeatureTitle: "Invented Film", FeatureYear: 1999}, Decision{Rejected: RejectNumbering}},
	}
	for _, c := range cases {
		if got := Score(target, c.candidate); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestScore_HearingImpairedAndEpisodeRules(t *testing.T) {
	episode := Target{FileName: "Invented.Show.S01E02.720p.WEB-DL-GRP.mkv", Title: "Invented Show", Season: 1, Episode: 2, Language: "en", HearingImpaired: "only"}
	if got := Score(episode, subtitleprovider.Candidate{Language: "en", Season: 1, Episode: 2}); got.Rejected != RejectHearingImpaired {
		t.Errorf("a plain track under an only-hearing-impaired rule: %+v", got)
	}
	episode.HearingImpaired = "ignore"
	if got := Score(episode, subtitleprovider.Candidate{Language: "en", HearingImpaired: true, Season: 1, Episode: 2}); got.Rejected != RejectHearingImpaired {
		t.Errorf("a hearing-impaired track under an ignore rule: %+v", got)
	}
	if got := Score(episode, subtitleprovider.Candidate{Language: "en", Season: 1, Episode: 3}); got.Rejected != RejectNumbering {
		t.Errorf("another episode: %+v", got)
	}
	if got := Score(episode, subtitleprovider.Candidate{Language: "en", Season: 1, Episode: 2}); got.Rejected != "" {
		t.Errorf("the right episode: %+v", got)
	}
}
